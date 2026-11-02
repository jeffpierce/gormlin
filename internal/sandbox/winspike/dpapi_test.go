//go:build winspike && windows

package winspike

import (
	"bytes"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapiRoundTrip encrypts and decrypts with the user's DPAPI key. A child that
// can do this can also decrypt anything Gormlin protected with DPAPI and no
// extra entropy, whatever files it can or cannot read.
func dpapiRoundTrip() error {
	plain := []byte("spike")
	in := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	var enc windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, 0, &enc); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(enc.Data)))
	var dec windows.DataBlob
	if err := windows.CryptUnprotectData(&enc, nil, nil, 0, nil, 0, &dec); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dec.Data)))
	if !bytes.Equal(unsafe.Slice(dec.Data, dec.Size), plain) {
		return errors.New("round trip mismatch")
	}
	return nil
}
