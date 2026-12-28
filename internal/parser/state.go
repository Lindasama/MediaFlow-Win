package parser

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// StateDir creates only validated single components beneath a trusted app root.
// Never use MkdirAll through a user-controlled junction.
func StateDir(root string, parts ...string) (string, error) {
	dir, err := Absolute(root)
	if err != nil {
		return "", err
	}
	if _, err = ReadPath(dir); err != nil {
		return "", err
	}
	for _, name := range parts {
		if name == "" || SanitizeName(name) != name {
			return "", errors.New("无效数据目录")
		}
		dir = filepath.Join(dir, name)
		native, err := Native(dir)
		if err != nil {
			return "", err
		}
		if err = os.Mkdir(native, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if _, err = ReadPath(dir); err != nil {
			return "", err
		}
		info, err := os.Lstat(native)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", errors.New("数据目录被文件占用")
		}
	}
	return dir, nil
}

func StateRead(path string, max int64) ([]byte, error) {
	name, err := AppFile(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("文件过大 %s", filepath.Base(path))
	}
	return data, nil
}

func StateWrite(path string, data []byte) (err error) {
	target, err := AppFile(path)
	if err != nil {
		return err
	}
	parent, err := ReadPath(filepath.Dir(path))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".mf-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	copy, err := StateRead(f.Name(), int64(len(data)))
	if err != nil {
		return err
	}
	if !bytes.Equal(copy, data) {
		return errors.New("临时文件回读不一致")
	}
	return os.Rename(f.Name(), target)
}
