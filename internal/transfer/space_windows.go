package transfer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"mediaflow/internal/parser"
)

// Use the caller's quota on the destination volume, including mapped shares.
// A new library may have no directory yet. Do not create one to take a reading.
func (e *Engine) AvailableSpace() (uint64, error) {
	for dir := e.root; ; dir = filepath.Dir(dir) {
		path, err := parser.ReadPath(dir)
		if errors.Is(err, os.ErrNotExist) && filepath.Dir(dir) != dir {
			continue
		}
		if err != nil {
			return 0, err
		}
		name, err := windows.UTF16PtrFromString(strings.TrimRight(path, "\\") + "\\")
		if err != nil {
			return 0, err
		}
		var available uint64
		if err = windows.GetDiskFreeSpaceEx(name, &available, nil, nil); err != nil {
			return 0, err
		}
		return available, nil
	}
}
