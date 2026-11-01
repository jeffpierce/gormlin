//go:build !windows

package secretstore

import (
	"errors"
	"runtime"

	"github.com/zalando/go-keyring"
)

var platformMethod = func() string {
	if runtime.GOOS == "darwin" {
		return "macOS Keychain"
	}
	return "Secret Service"
}()

func platformProtect(id string, plain []byte) (string, error) {
	if err := keyring.Set(KeyringService, id, string(plain)); err != nil {
		return "", err
	}
	return keyringPrefix + id, nil
}

func platformDPAPIOpen([]byte) ([]byte, error) {
	return nil, errors.New("DPAPI value on a non-Windows platform")
}

func platformKeyringGet(id string) ([]byte, error) {
	v, err := keyring.Get(KeyringService, id)
	if err != nil {
		return nil, err
	}
	return []byte(v), nil
}

func platformKeyringDelete(id string) error {
	err := keyring.Delete(KeyringService, id)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}
