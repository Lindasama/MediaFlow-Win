package deploy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mediaflow/internal/parser"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Version = "1.8.2"
const repo = "Lindasama/MediaFlow-Win"
const program = "RinSort.exe"
const legacyProgram = "MediaFlow.exe"
const maxZip = 96 << 20
const maxExe = 160 << 20

var stable = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

type Release struct {
	Version     string `json:"version"`
	Newer       bool   `json:"newer"`
	url, digest string
}
type Package struct {
	path string
	name string
	hash [32]byte
}

// Keep the original executable path for existing services, shortcuts and qBittorrent hooks.
func validProgram(name string) bool {
	return strings.EqualFold(name, program) || strings.EqualFold(name, legacyProgram)
}

func newer(tag string) (bool, error) {
	a, b := stable.FindStringSubmatch(tag), stable.FindStringSubmatch("v"+Version)
	if len(a) != 4 || len(b) != 4 {
		return false, errors.New("无效的稳定版版本号")
	}
	for i := 1; i < 4; i++ {
		x, e := strconv.Atoi(a[i])
		if e != nil {
			return false, e
		}
		y, e := strconv.Atoi(b[i])
		if e != nil {
			return false, e
		}
		if x != y {
			return x > y, nil
		}
	}
	return false, nil
}

func request(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "RinSort/"+Version)
	client := http.Client{Timeout: 22 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || r.URL.Scheme != "https" || r.URL.User != nil || r.URL.Port() != "" {
			return errors.New("拒绝更新重定向")
		}
		switch r.URL.Hostname() {
		case "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
			return nil
		}
		return errors.New("更新下载域名无效")
	}}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接 GitHub 更新服务，请检查网络或稍后重试")
	}
	if res.StatusCode != 200 {
		return nil, errors.Join(fmt.Errorf("GitHub HTTP %d", res.StatusCode), res.Body.Close())
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err = errors.Join(err, res.Body.Close()); err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("更新内容过大")
	}
	return b, nil
}

func Check(ctx context.Context) (r Release, err error) {
	raw, err := request(ctx, "https://api.github.com/repos/"+repo+"/releases/latest", 2<<20)
	if err != nil {
		return r, err
	}
	return parseRelease(raw)
}

func parseRelease(raw []byte) (r Release, err error) {
	var data struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct{ Name, Digest string }
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		return r, err
	}
	if data.Draft || data.Prerelease {
		return r, errors.New("仅支持稳定版升级")
	}
	if r.Newer, err = newer(data.Tag); err != nil {
		return r, err
	}
	r.Version = strings.TrimPrefix(data.Tag, "v")
	if !r.Newer {
		return r, nil
	}
	name := "RinSort-" + data.Tag + "-windows-amd64.zip"
	for _, a := range data.Assets {
		if a.Name == name && regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(a.Digest) {
			r.url = "https://github.com/" + repo + "/releases/download/" + data.Tag + "/" + name
			r.digest = a.Digest
			return r, nil
		}
	}
	return r, errors.New("未找到带 SHA-256 摘要的 Windows x64 发行包，已停止升级")
}

func extract(raw []byte, digest string) ([]byte, error) {
	if fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != digest {
		return nil, errors.New("发行包 SHA-256 不匹配")
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	var binary []byte
	for _, file := range z.File {
		if !strings.EqualFold(file.Name, program) {
			continue
		}
		if binary != nil || !file.Mode().IsRegular() || file.UncompressedSize64 > maxExe {
			return nil, errors.New("发行包内程序条目异常")
		}
		f, e := file.Open()
		if e != nil {
			return nil, e
		}
		binary, e = io.ReadAll(io.LimitReader(f, maxExe+1))
		if e = errors.Join(e, f.Close()); e != nil {
			return nil, e
		}
	}
	if len(binary) == 0 || len(binary) > maxExe {
		return nil, errors.New("缺少有效的 RinSort.exe")
	}
	image, err := pe.NewFile(bytes.NewReader(binary))
	if err != nil {
		return nil, err
	}
	hdr, ok := image.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || image.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || hdr.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI || image.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return nil, errors.New("需要 Windows x64 桌面程序")
	}
	return binary, image.Close()
}

func Stage(ctx context.Context, dir, version string, sources []string) (*Package, error) {
	if !Desktop() {
		return nil, errors.New("仅限 Windows 桌面模式")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe, err = parser.Absolute(exe)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(exe)
	if !validProgram(name) || !strings.EqualFold(exe, filepath.Join(dir, name)) {
		return nil, errors.New("请使用 RinSort.exe 或保留旧版文件名 MediaFlow.exe")
	}
	for _, src := range sources {
		if parser.Within(src, dir) || parser.Within(filepath.Join(dir, "updates"), src) {
			return nil, errors.New("程序更新目录与源目录重叠")
		}
	}
	r, err := Check(ctx)
	if err != nil {
		return nil, err
	}
	if !r.Newer || r.Version != version {
		return nil, errors.New("版本已变化，请重新检查更新")
	}
	raw, err := request(ctx, r.url, maxZip)
	if err != nil {
		return nil, err
	}
	body, err := extract(raw, r.digest)
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	stage, err := parser.StateDir(dir, "updates", fmt.Sprintf("%x", nonce))
	if err != nil {
		return nil, err
	}
	path := filepath.Join(stage, "next.exe")
	if err = parser.StateWrite(path, body); err != nil {
		return nil, err
	}
	return &Package{path: path, name: name, hash: sha256.Sum256(body)}, nil
}

// Apply is called only after all workers and the database have closed. Keep
// the old image in the unique staging directory. Never replace another file.
func (p *Package) Apply(dir string) error {
	return p.replace(dir, launchUpdate)
}

func launchUpdate(path string, watch bool) error {
	cmd := exec.Command(path, "paused")
	if err := cmd.Start(); err != nil {
		return err
	}
	if !watch {
		return cmd.Process.Release()
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		return nil
	}
}

func (p *Package) replace(dir string, launch func(string, bool) error) error {
	if !validProgram(p.name) || !strings.EqualFold(filepath.Dir(filepath.Dir(p.path)), filepath.Join(dir, "updates")) || filepath.Base(p.path) != "next.exe" {
		return errors.New("无效的程序暂存路径")
	}
	body, err := parser.StateRead(p.path, maxExe)
	if err != nil {
		return err
	}
	if sha256.Sum256(body) != p.hash {
		return errors.New("待安装程序发生变化")
	}
	next, err := parser.AppFile(p.path)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, p.name)
	live, err := parser.AppFile(path)
	if err != nil {
		return err
	}
	old, err := parser.AppFile(filepath.Join(filepath.Dir(p.path), "previous.exe"))
	if err != nil {
		return err
	}
	restart := func(cause error) error { return errors.Join(cause, launch(path, false)) }
	if err = moveNew(live, old); err != nil {
		return restart(err)
	}
	restore := func(cause error) error {
		if e := moveNew(old, live); e != nil {
			return errors.Join(cause, e)
		}
		return restart(cause)
	}
	if err = moveNew(next, live); err != nil {
		return restore(err)
	}
	if err = launch(path, true); err == nil {
		return nil
	}
	if e := moveNew(live, next); e != nil {
		return errors.Join(err, e)
	}
	return restore(err)
}
