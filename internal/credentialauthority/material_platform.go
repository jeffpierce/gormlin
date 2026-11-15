package credentialauthority

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/secretstore"
)

func materialSubject(sourceID string) string { return "provider key " + sourceID }

// protectProviderMaterial seals value in the platform store (DPAPI, or a
// keychain item named for the source). When the store fails it returns the
// plaintext payload, protected=false, and the cause is recorded for Admin and
// logged as credential.material.unprotected; the key is never refused.
func protectProviderMaterial(sourceID string, value []byte) (blob []byte, protected bool, err error) {
	if len(value) == 0 {
		return nil, false, errors.New("provider material is empty")
	}
	wire, perr := secretstore.ProtectVersion("provider/"+sourceID, value)
	if perr != nil {
		secretstore.NoteUnprotected(materialSubject(sourceID), perr)
		return append([]byte(nil), value...), false, nil
	}
	secretstore.ClearNotice(materialSubject(sourceID))
	return []byte(wire), true, nil
}

// unprotectProviderMaterial opens a stored blob. protected is false for a
// plaintext row (an earlier build), which the caller upgrades in place.
func unprotectProviderMaterial(value []byte) (payload []byte, protected bool, err error) {
	if len(value) == 0 {
		return nil, false, errors.New("provider material is empty")
	}
	plain, protected, err := secretstore.Unprotect(string(value))
	return plain, protected, err
}

// releaseProviderMaterial removes any keychain item behind a stored blob.
func releaseProviderMaterial(blob []byte) error { return secretstore.Delete(string(blob)) }
