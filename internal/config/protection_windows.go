package config

import (
	"errors"
	"golang.org/x/sys/windows"
	"unsafe"
)

func protectData(data []byte, encrypt bool) (out []byte, err error) {
	if len(data) == 0 || len(data) > 16<<20 {
		return nil, errors.New("凭据长度无效")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var result windows.DataBlob
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &result)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &result)
	}
	if err != nil {
		return nil, err
	}
	out = append([]byte(nil), unsafe.Slice(result.Data, int(result.Size))...)
	_, err = windows.LocalFree(windows.Handle(unsafe.Pointer(result.Data)))
	return out, err
}
