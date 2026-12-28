//go:build !windows

package storage

import (
	"errors"
	"golang.org/x/sys/unix"
	"mediaflow/internal/parser"
	"os"
	"path/filepath"
)

func Lock(dir string) (func() error, error) {
	path, err := parser.AppFile(filepath.Join(dir, ".mediaflow.lock"))
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_NB|unix.LOCK_EX); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f.Close, nil
}
