//go:build windows

package scheduler

import (
	"errors"
	"os"
	"syscall"
)

// Do not grant FILE_SHARE_WRITE or FILE_SHARE_DELETE. CreateFile fails if a
// downloader still holds write access. Only a read handle is ever requested.
func openReader(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33)) {
			return nil, errors.Join(errWriting, err)
		}
		return nil, &os.PathError{Op: "open read-only", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
