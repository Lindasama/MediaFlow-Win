//go:build !windows

package transfer

import "os"

// Only Windows exposes persistent file IDs to this application.
func fileID(f *os.File) (string, error) { return "", nil }

func singleLink(f *os.File) bool { return false }
func renameNew(from, to string) error {
	if err := absent(to); err != nil {
		return err
	}
	return os.Rename(from, to)
}
