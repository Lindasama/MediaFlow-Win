package transfer

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type Finding struct {
	RecordID int64  `json:"record_id,omitempty"`
	Video    bool   `json:"video,omitempty"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Advice   string `json:"advice"`
}

type Health struct {
	Artwork   []ArtworkFinding `json:"artwork,omitempty"`
	ArtCount  int              `json:"art_count"`
	At        time.Time        `json:"at"`
	Scanned   int              `json:"scanned"`
	Managed   int              `json:"managed"`
	Issues    int              `json:"issues"`
	Counts    map[string]int   `json:"counts"`
	Items     []Finding        `json:"items"`
	Available *uint64          `json:"available,omitempty"`
}

func (h *Health) add(kind, path, advice string) {
	h.Counts[kind]++
	h.Issues++
	if len(h.Items) < 1000 {
		h.Items = append(h.Items, Finding{Kind: kind, Path: path, Advice: advice})
	}
}

func videoName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mkv", ".mp4", ".ts", ".avi", ".mov", ".iso":
		return true
	}
	return false
}

func (e *Engine) CheckLibrary(ctx context.Context, db *database.Store, progress func(int)) (Health, error) {
	if len(e.targets) > 0 {
		total := Health{At: time.Now().UTC(), Counts: map[string]int{}, Items: []Finding{}}
		for _, root := range e.roots() {
			one := *e
			one.root = root
			one.targets = nil
			h, err := one.CheckLibrary(ctx, db, func(n int) {
				if progress != nil {
					progress(total.Scanned + n)
				}
			})
			if err != nil {
				if ctx.Err() != nil {
					return total, ctx.Err()
				}
				total.add("无法读取", root, err.Error())
				continue
			}
			total.Scanned += h.Scanned
			total.Managed += h.Managed
			total.ArtCount += h.ArtCount
			total.Artwork = append(total.Artwork, h.Artwork[:min(len(h.Artwork), 1000-len(total.Artwork))]...)
			total.Issues += h.Issues
			for k, v := range h.Counts {
				total.Counts[k] += v
			}
			total.Items = append(total.Items, h.Items[:min(len(h.Items), 1000-len(total.Items))]...)
			if h.Available != nil && (total.Available == nil || *h.Available < *total.Available) {
				total.Available = h.Available
			}
		}
		return total, nil
	}
	h := Health{At: time.Now().UTC(), Counts: map[string]int{}, Items: []Finding{}}
	// A NAS root may include an adjacent Downloads folder. Do not report
	// downloads as unmanaged library files, even for nested source roots.
	inSource := func(path string) bool {
		for _, src := range e.sources {
			if parser.Within(src, path) {
				return true
			}
		}
		return false
	}
	if inSource(e.root) {
		return h, errors.New("媒体库位于下载源目录下")
	}
	if _, err := parser.ReadPath(e.root); err != nil {
		return h, fmt.Errorf("媒体库不可用，请检查目录或共享连接: %w", err)
	}
	if n, err := e.AvailableSpace(); err == nil {
		h.Available = &n
		if n < 5<<30 {
			h.add("空间不足", e.root, "可用空间低于 5 GiB。检查暂存版本和待传输文件大小。")
		}
	} else {
		h.add("空间未知", e.root, "请检查共享配额或查看系统磁盘信息。")
	}
	files, old, err := db.AuditFiles(ctx)
	if err != nil {
		return h, err
	}
	held, err := db.HeldEditions(ctx)
	if err != nil {
		return h, err
	}
	live := make(map[string]int64)
	for _, f := range files {
		if len(f.Owners) > 0 {
			live[strings.ToLower(f.Path)] = f.Owners[0]
		}
	}
	for _, v := range held {
		files = append(files, v.Stored...)
	}
	known := map[string]database.PublishedFile{}
	for _, f := range files {
		if parser.Within(e.root, f.Path) && !inSource(f.Path) {
			known[strings.ToLower(f.Path)] = f
		}
	}
	h.Managed = len(known)
	legacy := map[string]bool{}
	for _, path := range old {
		if parser.Within(e.root, path) && !inSource(path) {
			legacy[strings.ToLower(path)] = true
			h.add("清单缺失", path, "旧记录没有对应的入库清单，请人工核对，暂勿回滚。")
		}
	}
	var walk func(string) error
	walk = func(dir string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		native, err := parser.ReadPath(dir)
		if err != nil {
			h.add("无法读取", dir, err.Error())
			return nil
		}
		entries, err := os.ReadDir(native)
		if err != nil {
			h.add("无法读取", dir, err.Error())
			return nil
		}
		var stems []string
		for _, item := range entries {
			if !item.IsDir() && item.Type()&os.ModeSymlink == 0 && videoName(item.Name()) {
				stems = append(stems, strings.TrimSuffix(item.Name(), filepath.Ext(item.Name())))
			}
		}
		for _, item := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := item.Name()
			path := filepath.Join(dir, name)
			if item.IsDir() && inSource(path) {
				continue
			}
			if parser.SanitizeName(name) != name || item.Type()&os.ModeSymlink != 0 {
				h.add("已跳过", path, "不跟随链接或不安全路径，请核对实际位置。")
				continue
			}
			if item.IsDir() {
				if err = walk(path); err != nil {
					return err
				}
				continue
			}
			h.Scanned++
			if progress != nil && h.Scanned%50 == 0 {
				progress(h.Scanned)
			}
			k := strings.ToLower(path)
			if f, ok := known[k]; ok {
				delete(known, k)
				stat, statErr := item.Info()
				if statErr != nil {
					h.add("无法读取", path, statErr.Error())
				} else if !stat.Mode().IsRegular() || stat.Size() != f.Size || stat.ModTime().UnixNano() != f.Modified {
					h.add("文件改动", path, "大小或修改时间与清单不同，请先核对外部修改或备份。")
				} else if limit := e.targetWidth(path); limit > 0 && live[k] > 0 {
					dim, readErr := readDimensions(path)
					if readErr != nil {
						if !errors.Is(readErr, image.ErrFormat) {
							h.add("图片读取失败", path, readErr.Error())
						}
					} else if dim.Width < limit {
						h.ArtCount++
						if len(h.Artwork) < 1000 {
							h.Artwork = append(h.Artwork, ArtworkFinding{RecordID: live[k], Path: path, Current: dim, Target: limit})
						}
					}
				}
				continue
			}
			if legacy[k] {
				continue
			}
			switch strings.ToLower(filepath.Ext(name)) {
			case ".part", ".bak", ".undo", ".hold":
				h.add("待核临时文件", path, "检查是否有传输或恢复任务，保留现场并等待操作结束。")
			case ".ass", ".srt", ".sup", ".vtt", ".ssa":
				matched := false
				for _, stem := range stems {
					if _, ok := subtitleSuffix(stem, strings.TrimSuffix(name, filepath.Ext(name))+".srt"); ok {
						matched = true
						break
					}
				}
				if !matched {
					h.add("疑似孤立字幕", path, "检查同目录是否有匹配的视频及语言后缀。")
				}
			default:
				if videoName(name) {
					h.add("未登记视频", path, "可能是手动整理或其他程序入库，请核对来源后再处理。")
				}
			}
		}
		return nil
	}
	if err = walk(e.root); err != nil {
		return h, err
	}
	paths := make([]string, 0, len(known))
	for k := range known {
		paths = append(paths, k)
	}
	sort.Strings(paths)
	for _, k := range paths {
		if err = ctx.Err(); err != nil {
			return h, err
		}
		f := known[k]
		if lost, err := e.missing(f.Path, nil); err != nil {
			h.add("无法读取", f.Path, err.Error())
		} else if lost {
			n := len(h.Items)
			h.add("文件缺失", f.Path, "请先核对媒体库和共享连接，再从备份恢复。")
			if id := live[k]; id > 0 && n < len(h.Items) {
				h.Items[n].RecordID = id
				h.Items[n].Video = videoName(f.Path)
				h.Items[n].Advice = "可按原入库清单补齐缺失文件，保留现有文件。"
			}
		}
	}
	return h, nil
}
