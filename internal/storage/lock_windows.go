package storage

import (
	"errors"
	"golang.org/x/sys/windows"
	"mediaflow/internal/parser"
	"path/filepath"
)

// Exclusive sharing denies a second writer. Windows releases the handle
// even when the service is terminated unexpectedly.
func Lock(dir string) (func() error, error) {
	path, err := parser.AppFile(filepath.Join(dir, ".mediaflow.lock"))
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, errors.New("此目录已有 MediaFlow 实例运行")
	}
	if err != nil {
		return nil, err
	}
	return func() error { return windows.CloseHandle(h) }, nil
}
