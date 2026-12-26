package parser

import (
	"errors"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func checkDrive(path string) error {
	volume, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	if err != nil {
		return err
	}
	if windows.GetDriveType(volume) == windows.DRIVE_REMOTE {
		return errors.New("映射网络盘请使用 NAS 模式并填写 UNC 路径")
	}
	return nil
}
