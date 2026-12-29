//go:build !windows

package deploy

import (
	"context"
	"errors"
)

var unsupported = errors.New("仅支持 Windows 桌面")

func Desktop() bool                                       { return false }
func Startup(*bool) (bool, error)                         { return false, unsupported }
func Service([]string, func(context.Context) error) error { return unsupported }
func nativeTray(context.Context, int, func(error)) error  { return unsupported }
func moveNew(string, string) error                        { return unsupported }
