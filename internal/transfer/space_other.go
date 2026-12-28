//go:build !windows

package transfer

import "errors"

// Windows drive and SMB quotas are unavailable on other hosts.
func (e *Engine) AvailableSpace() (uint64, error) { return 0, errors.ErrUnsupported }
