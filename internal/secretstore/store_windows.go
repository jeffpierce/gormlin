//go:build windows

package secretstore

import (
	"encoding/base64"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const platformMethod = "Windows DPAPI"

func platformProtect(_ string, plain []byte) (string, error) {
	in := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return "", err
	}
	sealed := append([]byte(nil), unsafe.Slice(out.Data, out.Size)...)
	if _, err := windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))); err != nil {
		return "", err
	}
	return dpapiPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func platformDPAPIOpen(sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, errors.New("protected secret is empty")
	}
	in := windows.DataBlob{Size: uint32(len(sealed)), Data: &sealed[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	if out.Data == nil || out.Size == 0 {
		return nil, errors.New("protected secret opened to nothing")
	}
	plain := append([]byte(nil), unsafe.Slice(out.Data, out.Size)...)
	clear(unsafe.Slice(out.Data, out.Size))
	if _, err := windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))); err != nil {
		return nil, err
	}
	return plain, nil
}

func platformKeyringGet(string) ([]byte, error) {
	return nil, errors.New("keychain reference on Windows")
}

func platformKeyringDelete(string) error { return errors.New("keychain reference on Windows") }
