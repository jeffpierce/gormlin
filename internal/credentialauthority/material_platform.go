package credentialauthority

import "errors"

// Pre-polish account material is stored as-is. There is no OS credential
// service, encryption key, or unlock prompt in this path on any platform.
func protectProviderMaterial(value []byte) ([]byte, error) {
	if len(value) == 0 {
		return nil, errors.New("provider material is empty")
	}
	return append([]byte(nil), value...), nil
}

func unprotectProviderMaterial(value []byte) ([]byte, error) {
	if len(value) == 0 {
		return nil, errors.New("provider material is empty")
	}
	return append([]byte(nil), value...), nil
}
