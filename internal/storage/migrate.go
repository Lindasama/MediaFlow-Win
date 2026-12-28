// Package storage switches complete, verified generations into service.
// No worker is running during this phase and no download is opened for write.
package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

type Report struct {
	Schema       int             `json:"schema_version"`
	At           time.Time       `json:"at"`
	Backup       string          `json:"backup"`
	Digest       string          `json:"digest"`
	ConfigDigest string          `json:"config_digest"`
	Converted    string          `json:"converted"`
	Counts       database.Counts `json:"counts"`
}

func ReadReport(dir string) (r Report, err error) {
	raw, err := parser.StateRead(filepath.Join(dir, "data", "storage.json"), 1<<20)
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(raw, &r)
	if err == nil && r.Schema != 2 {
		err = errors.New("未知的数据存储版本")
	}
	return r, err
}

func Initialize(ctx context.Context, dir string) (config.Config, error) {
	var c config.Config
	oldPath := config.DatabasePath(dir, false)
	active := config.DatabasePath(dir, true)
	hasConfig, err := config.Exists(filepath.Join(dir, config.Filename))
	if err != nil {
		return c, err
	}
	hasDB, err := config.Exists(active)
	if err != nil {
		return c, err
	}
	legacy, err := config.Exists(oldPath)
	if err != nil {
		return c, err
	}
	if !hasConfig && (hasDB || legacy) {
		return c, errors.New("发现已有数据库但缺少 config.json，已停止初始化，请还原对应配置")
	}
	c, err = config.LoadOrCreate(dir)
	if err != nil {
		return c, err
	}
	if err = ctx.Err(); err != nil {
		return c, err
	}
	if c.Hybrid {
		if !hasDB {
			return c, errors.New("生效数据库缺失，已阻止创建空库")
		}
		report, e := ReadReport(dir)
		if e != nil {
			return c, e
		}
		if err = database.ValidateDeployment(ctx, active, report.Backup); err != nil {
			return c, err
		}
		return c, clearPending(dir, report.ConfigDigest)
	}
	raw, err := parser.StateRead(filepath.Join(dir, config.Filename), 16<<20)
	if err != nil {
		return c, err
	}
	r := Report{Schema: 2, At: time.Now().UTC(), ConfigDigest: fmt.Sprintf("%x", sha256.Sum256(raw))}
	var columns string
	if legacy {
		r.Digest, columns, err = database.MigrationDigest(ctx, oldPath, "")
		if err != nil {
			return c, err
		}
	}
	if hasDB {
		// A crash may leave the validated database in place before the root
		// configuration pointer was switched. Never reuse a different deployment.
		prior, e := ReadReport(dir)
		if e != nil {
			return c, e
		}
		marker, e := parser.StateRead(filepath.Join(dir, "data", "activation.pending"), 512)
		if e != nil || string(marker) != prior.ConfigDigest || prior.Digest != r.Digest || prior.ConfigDigest != r.ConfigDigest {
			return c, errors.New("新旧数据同时存在且无法确定迁移状态，未覆盖任何数据库")
		}
		actual, _, e := database.MigrationDigest(ctx, active, "")
		if e != nil {
			return c, e
		}
		if actual != prior.Converted {
			return c, errors.New("待启用的数据已变化，请检查迁移报告")
		}
		if e = database.ValidateDeployment(ctx, active, prior.Backup); e != nil {
			return c, e
		}
	} else {
		dest, e := parser.Native(filepath.Join(dir, "data"))
		if e != nil {
			return c, e
		}
		if _, e = os.Lstat(dest); !errors.Is(e, os.ErrNotExist) {
			if e != nil {
				return c, e
			}
			return c, errors.New("data 目录已存在但缺少有效数据库，已保留现场")
		}
		var nonce [8]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return c, err
		}
		r.Backup = fmt.Sprintf("%s-%x", r.At.Format("20060102-150405"), nonce)
		backup, e := parser.StateDir(dir, "backups", "migration", r.Backup)
		if e != nil {
			return c, e
		}
		if e = parser.StateWrite(filepath.Join(backup, config.Filename), raw); e != nil {
			return c, e
		}
		stage, e := parser.StateDir(backup, "stage")
		if e != nil {
			return c, e
		}
		path := filepath.Join(stage, "mediaflow.db")
		if legacy {
			copyPath := filepath.Join(backup, "mediaflow.db")
			if e = database.BackupSQLite(ctx, oldPath, copyPath); e != nil {
				return c, e
			}
			if e = database.BackupSQLite(ctx, copyPath, path); e != nil {
				return c, e
			}
		}
		if e = convert(ctx, path, columns, &r); e != nil {
			return c, e
		}
		report, e := json.MarshalIndent(r, "", "  ")
		if e != nil {
			return c, e
		}
		for _, p := range []string{filepath.Join(backup, "manifest.json"), filepath.Join(stage, "storage.json")} {
			if e = parser.StateWrite(p, report); e != nil {
				return c, e
			}
		}
		if e = parser.StateWrite(filepath.Join(stage, "activation.pending"), []byte(r.ConfigDigest)); e != nil {
			return c, e
		}
		from, e := parser.ReadPath(stage)
		if e != nil {
			return c, e
		}
		if e = os.Rename(from, dest); e != nil {
			return c, e
		}
	}
	now, err := parser.StateRead(filepath.Join(dir, config.Filename), 16<<20)
	if err != nil {
		return c, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(now)) != r.ConfigDigest {
		return c, errors.New("迁移时原配置被修改，已保留两份数据")
	}
	if legacy {
		current, _, e := database.MigrationDigest(ctx, oldPath, columns)
		if e != nil {
			return c, e
		}
		if current != r.Digest {
			return c, errors.New("旧数据库在迁移中被修改，未切换配置")
		}
	}
	c.Hybrid = true
	c, err = c.Commit(dir)
	if err != nil {
		return c, err
	}
	return c, clearPending(dir, r.ConfigDigest)
}

func convert(ctx context.Context, path, columns string, r *Report) (err error) {
	db, err := database.Open(ctx, path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err = db.MigrationCheck(ctx); err != nil {
		return err
	}
	if r.Counts, err = db.Counts(ctx); err != nil {
		return err
	}
	if r.Digest != "" {
		d, _, e := database.MigrationDigest(ctx, path, columns)
		if e != nil {
			return e
		}
		if d != r.Digest {
			return errors.New("任务、路径、指纹或设置校验失败，未切换数据库")
		}
	}
	if err = db.RemoveConfigCopies(ctx); err != nil {
		return err
	}
	if err = db.SetDeployment(ctx, r.Backup); err != nil {
		return err
	}
	r.Converted, _, err = database.MigrationDigest(ctx, path, "")
	return err
}

func clearPending(dir, expected string) error {
	path, err := parser.AppFile(filepath.Join(dir, "data", "activation.pending"))
	if err != nil {
		return err
	}
	raw, err := parser.StateRead(path, 512)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(expected) != 64 || string(raw) != expected {
		return errors.New("迁移标记不匹配，已保留现场")
	}
	if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
