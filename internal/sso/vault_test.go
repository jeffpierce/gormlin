package sso

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// The real sealed file, through the OS secret store: the refresh token is
// never on disk in plain text, a restart restores the session, and sign-out
// then sign-in in one run still restores after the next restart (sealedfile's
// Remove retires its File, so the vault must reopen it).
func TestSealedVaultAcrossSignOutAndRestart(t *testing.T) {
	root := t.TempDir()
	vault := &sealCounter{Vault: SealedVault(root)}
	// Gormlin without SSO restores at every boot: that read creates no key.
	if _, err := vault.Read(); !os.IsNotExist(err) {
		t.Fatalf("empty vault read: %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("an empty vault's read created %d entries under the data root", len(entries))
	}
	if err := vault.Write([]byte("probe")); err != nil {
		t.Skipf("OS secret store unavailable here: %v", err)
	}
	if err := vault.Remove(); err != nil {
		t.Fatal(err)
	}
	r := newFlowRig(t)
	r.sealed = vault
	r.a = r.authority(t)

	r.signIn(t)
	assertNoPlainToken(t, root)
	// A restart is a new process: the restored authority carries on, and the
	// old one does nothing more (two live authorities never share a vault).
	// The restore shows the session signed in before it seals the redeemed refresh token (session.go restore:
	// installLocked, then seal), so the state alone does not say the seal is done. Wait for the restore's vault
	// write too: a seal still running when the test returns writes under the data root while the temporary
	// directory is removed, and on Windows that removal fails with "The directory is not empty."
	restart := func() *Authority {
		sealed := vault.writes.Load()
		next := r.authority(t)
		next.Start()
		waitFor(t, func() bool { s := next.View("").Session.State; return s == StateSignedIn || s == StateSignedOut })
		if next.View("").Session.State == StateSignedIn {
			waitFor(t, func() bool { return vault.writes.Load() > sealed })
		}
		return next
	}
	if r.a = restart(); r.a.View("").Session.State != StateSignedIn {
		t.Fatalf("first restart: %+v", r.a.View("").Session)
	}

	r.a.SignOut(context.Background(), "operator")
	if _, err := vault.Read(); !os.IsNotExist(err) {
		t.Fatalf("after sign-out the sealed session must be gone: %v", err)
	}
	r.signIn(t)
	assertNoPlainToken(t, root)
	if s := restart().View("").Session; s.State != StateSignedIn {
		t.Fatalf("restart after sign-out and sign-in: %+v", s)
	}
}

func assertNoPlainToken(t *testing.T, root string) {
	t.Helper()
	found := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		found++
		if raw, _ := os.ReadFile(path); bytes.Contains(raw, []byte("zzrefresh-")) || bytes.Contains(raw, []byte("sub-zz-1")) {
			t.Errorf("%s holds the refresh token or subject in plain text", path)
		}
		return nil
	})
	if found == 0 {
		t.Error("nothing was sealed under the data root")
	}
}

// sealCounter counts the vault writes that have returned, so a test can wait for a seal that runs after the
// session is already shown signed in.
type sealCounter struct {
	Vault
	writes atomic.Int64
}

func (v *sealCounter) Write(plain []byte) error {
	err := v.Vault.Write(plain)
	v.writes.Add(1)
	return err
}
