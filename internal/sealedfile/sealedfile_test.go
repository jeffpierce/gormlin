package sealedfile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func open(t *testing.T, root, name string) *File {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("secret-store tests run against Windows DPAPI; the keychain is not available to unattended tests on this platform")
	}
	f, err := Open(root, name)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return f
}

func TestRoundTripAndAbsent(t *testing.T) {
	root := t.TempDir()
	f := open(t, root, "cookies")
	if _, err := f.Read(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent Read = %v, want ErrNotExist", err)
	}
	want := []byte("ZZPSEUDO7731-round-trip")
	if err := f.Write(want); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "secure", "cookies.sealed"))
	if bytes.Contains(raw, want) {
		t.Fatal("plaintext visible in the sealed file")
	}
	// A reopen reads the same key back from the secret store.
	got, err := open(t, root, "cookies").Read()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("round trip = %q, %v", got, err)
	}
}

func TestTamperFailsRead(t *testing.T) {
	root := t.TempDir()
	f := open(t, root, "cookies")
	if err := f.Write([]byte("ZZPSEUDO7731-tamper")); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "secure", "cookies.sealed")
	raw, _ := os.ReadFile(p)
	raw[len(raw)-1] ^= 1
	os.WriteFile(p, raw, 0o600)
	if _, err := f.Read(); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tampered Read = %v, want authentication error", err)
	}
}

func TestSealedUnderAnotherNameFails(t *testing.T) {
	root := t.TempDir()
	a := open(t, root, "alpha")
	if err := a.Write([]byte("ZZPSEUDO7731-aad")); err != nil {
		t.Fatal(err)
	}
	// Give "beta" alpha's key and ciphertext: only the AAD differs.
	b := open(t, root, "beta")
	b.aead = a.aead
	raw, _ := os.ReadFile(filepath.Join(root, "secure", "alpha.sealed"))
	os.WriteFile(filepath.Join(root, "secure", "beta.sealed"), raw, 0o600)
	if _, err := b.Read(); err == nil {
		t.Fatal("file sealed under another name was accepted")
	}
}

func TestPlaintextBoundNamed(t *testing.T) {
	f := open(t, t.TempDir(), "cookies")
	err := f.Write(make([]byte, MaxPlaintext+1))
	if err == nil || !strings.Contains(err.Error(), "8 MiB") {
		t.Fatalf("oversize Write = %v, want error naming the 8 MiB bound", err)
	}
	if err := f.Write(make([]byte, MaxPlaintext)); err != nil {
		t.Fatalf("exactly 8 MiB refused: %v", err)
	}
}

func TestPlaintextKeyFileRefused(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "secure"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "secure", "cookies.key"), []byte("ZZPSEUDO7731-plain-key"), 0o600)
	f, err := Open(root, "cookies")
	if err == nil || f != nil || !strings.Contains(err.Error(), "refusing plaintext") {
		t.Fatalf("plaintext key file: Open = %v, %v", f, err)
	}
}

func TestBadNameRefused(t *testing.T) {
	for _, n := range []string{"", "Upper", "../x", strings.Repeat("a", 41)} {
		if _, err := Open(t.TempDir(), n); err == nil {
			t.Errorf("name %q accepted", n)
		}
	}
}

func TestRemove(t *testing.T) {
	root := t.TempDir()
	f := open(t, root, "cookies")
	f.Write([]byte("ZZPSEUDO7731-remove"))
	if err := f.Remove(); err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"cookies.sealed", "cookies.key"} {
		if _, err := os.Stat(filepath.Join(root, "secure", e)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still present: %v", e, err)
		}
	}
}

// A File keeps its key in memory; after Remove the key is gone from disk, so a
// later Write would seal data no future Open can read (found by st-sso on
// sign-out then sign-in in one run). Remove must retire the File.
func TestUseAfterRemoveRefused(t *testing.T) {
	f := open(t, t.TempDir(), "sso-refresh")
	if err := f.Write([]byte("one")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := f.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := f.Write([]byte("two")); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("Write after Remove = %v, want the removed refusal", err)
	}
	if _, err := f.Read(); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("Read after Remove = %v, want the removed refusal", err)
	}
}
