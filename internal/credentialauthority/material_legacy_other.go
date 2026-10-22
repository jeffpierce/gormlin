//go:build !windows && !(darwin && cgo)

package credentialauthority

import "errors"

func recoverLegacyProviderMaterial([]byte) ([]byte, error) {
	return nil, errors.New("legacy provider material is unavailable")
}
