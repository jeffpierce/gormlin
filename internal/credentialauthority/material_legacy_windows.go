//go:build windows

package credentialauthority

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// recoverLegacyProviderMaterial reads blobs written by pre-polish Windows
// builds. No new material is protected; ReadAPIKey rewrites a recovered blob.
func recoverLegacyProviderMaterial(value []byte) ([]byte, error) {
	if len(value) == 0 {
		return nil, errors.New("legacy provider material is empty")
	}
	in := windows.DataBlob{Size: uint32(len(value)), Data: &value[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	if out.Data == nil || out.Size == 0 {
		return nil, errors.New("legacy provider material is unavailable")
	}
	plain := append([]byte(nil), unsafe.Slice(out.Data, out.Size)...)
	zeroMaterial(unsafe.Slice(out.Data, out.Size))
	if _, err := windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))); err != nil {
		zeroMaterial(plain)
		return nil, err
	}
	return plain, nil
}
