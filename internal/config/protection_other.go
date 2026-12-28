//go:build !windows

package config

import "errors"

func protectData([]byte, bool) ([]byte, error) {
	return nil, errors.New("此凭据保护模式需要 Windows")
}
