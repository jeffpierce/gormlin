package sso

import (
	"errors"
	"os"
	"strings"
	"testing"
)

type identityFixtureVault struct {
	data      []byte
	removeErr error
	writes    int
}

func (v *identityFixtureVault) Read() ([]byte, error) {
	if len(v.data) == 0 {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), v.data...), nil
}
func (v *identityFixtureVault) Write(b []byte) error {
	v.writes++
	v.data = append([]byte(nil), b...)
	return nil
}
func (v *identityFixtureVault) Remove() error {
	if v.removeErr != nil {
		return v.removeErr
	}
	v.data = nil
	return nil
}

func TestReplacementWithoutRefreshTokenRetiresPriorIdentity(t *testing.T) {
	vault := &identityFixtureVault{data: []byte("synthetic prior session")}
	a := New(Config{Vault: vault})
	a.gen = 2
	a.seal(&session{subject: "new fixture identity"}, 2)
	if _, err := vault.Read(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("restart could still read previous identity")
	}
	if vault.writes != 0 || a.persistErr != "" {
		t.Fatal("replacement performed unexpected persistence")
	}
	vault.data = []byte("newer fixture session")
	a.seal(&session{subject: "stale operation"}, 1)
	if len(vault.data) == 0 {
		t.Fatal("stale generation erased current identity")
	}
	vault.removeErr = errors.New("fixture removal denied")
	a.seal(&session{subject: "new fixture identity"}, 2)
	if !strings.Contains(a.persistErr, "previous sign-in") {
		t.Fatal("failed removal was hidden from session view")
	}
}
