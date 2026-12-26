//go:build !windows

package scheduler

import "os"

// Other systems only provide the size, identity and timestamp checks.
func openReader(path string) (*os.File, error) { return os.Open(path) }
