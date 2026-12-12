package sso

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/sealedfile"
)

// VaultName is the sealed file that holds the refresh token.
const VaultName = "sso-refresh"

// SealedVault is the Vault over internal/sealedfile. It creates nothing until
// the first sign-in seals a refresh token, so a Gormlin without SSO keeps no
// SSO key on disk. When the OS secret store cannot protect the key, Write
// fails with the cause (notePersist shows it): the session then lasts only
// while Gormlin runs, never in plain text.
func SealedVault(dataRoot string) Vault { return sealedVault{root: dataRoot} }

// sealedVault opens the sealed file for each operation. sealedfile.Remove
// retires its File (the key goes with the data), so a sign-out followed by a
// sign-in needs a fresh Open, and a failed removal can be retried. The
// Authority serializes the calls. Read and Remove open nothing that is not on
// disk, because Open creates a key.
type sealedVault struct{ root string }

func (v sealedVault) Read() ([]byte, error) {
	if present, err := sealedfile.Present(v.root, VaultName); err != nil || !present {
		if err == nil {
			err = os.ErrNotExist
		}
		return nil, err
	}
	f, err := sealedfile.Open(v.root, VaultName)
	if err != nil {
		return nil, err
	}
	return f.Read()
}

func (v sealedVault) Write(plain []byte) error {
	f, err := sealedfile.Open(v.root, VaultName)
	if err != nil {
		return err
	}
	return f.Write(plain)
}

// Remove discards the sealed sign-in without opening it: the intent goes to disk first, so a secret store that
// cannot be reached (or any removal that fails) still keeps a restart from restoring it.
func (v sealedVault) Remove() error {
	return sealedfile.Discard(v.root, VaultName)
}

// notePersist records whether the last seal reached disk. The session panel
// shows a failure (view.go); the WARN names it at the sign-in it affects.
func (a *Authority) notePersist(subject string, gen uint64, err error, removing bool) {
	a.mu.Lock()
	if a.gen != gen {
		a.mu.Unlock()
		return
	}
	a.persistErr = ""
	if err != nil {
		if removing {
			a.persistErr = "The previous sign-in could not be removed from this machine. It may restore at next start. Sign out to retry removing it."
		} else {
			a.persistErr = "The refresh token could not be sealed on this machine (" + err.Error() + "), so the sign-in lasts only while Gormlin runs."
		}
	}
	a.mu.Unlock()
	a.changed()
	if err != nil {
		effect := "the sign-in session ends when Gormlin exits and must be repeated at next start"
		if removing {
			effect = "the previous identity may restore at next start; sign out to retry removal"
		}
		a.log.Warn("sso: session persistence failed", "effect", effect, "receipt", true,
			"subject", subject, "removing_previous", removing, "error", err.Error())
	}
}

// seal writes the refresh token unless the session changed meanwhile. vaultMu
// orders it with removal, so a sign-out never races a late write.
func (a *Authority) seal(s *session, gen uint64) {
	if a.cfg.Vault == nil {
		return
	}
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	a.mu.Lock()
	current := a.gen == gen
	a.mu.Unlock()
	if !current {
		return
	}
	if s.refreshToken == "" {
		err := a.cfg.Vault.Remove()
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		a.notePersist(s.subject, gen, err, true)
		return
	}
	plain, _ := json.Marshal(sealedSession{Version: 1, Issuer: s.issuer, ClientID: s.clientID, Sub: s.sub, Nonce: s.nonce, RefreshToken: s.refreshToken})
	defer clear(plain)
	a.notePersist(s.subject, gen, a.cfg.Vault.Write(plain), false)
}

// unseal removes the sealed session. A failure is a receipt and the returned
// error; the next sign-out retries it.
func (a *Authority) unseal(reason string) error {
	if a.cfg.Vault == nil {
		return nil
	}
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	if err := a.cfg.Vault.Remove(); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.log.Warn("sso: sealed session not removed", "receipt", true, "reason", reason, "error", err.Error(),
			"effect", "the sealed sign-in may restore at next start until a sign-out removes it")
		return err
	}
	return nil
}
