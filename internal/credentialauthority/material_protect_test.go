package credentialauthority

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/zalando/go-keyring"
)

// A plaintext row written by an earlier build is upgraded in place on first
// read, the key still reads back, and a delete leaves no row behind.
func TestPlaintextRowIsProtectedOnRead(t *testing.T) {
	if runtime.GOOS != "windows" {
		keyring.MockInit()
	}
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewProtectedMaterialStore(h)
	payload, err := encodeMaterial("src", "acct", "prov", "route", []byte("sk-live-123"))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Settings.Write(materialSection, materialDoc{Rows: []materialRow{{SourceID: "src", AccountID: "acct", ProviderID: "prov", RouteTypeID: "route", Blob: payload}}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key, err := s.ReadAPIKey(ctx, "src", "acct", "prov", "route")
	if err != nil || string(key) != "sk-live-123" {
		t.Fatalf("read: %q %v", key, err)
	}
	row, _, _ := s.materialRead("src")
	if !strings.HasPrefix(string(row.Blob), "gormsec1:") || strings.Contains(string(row.Blob), "sk-live-123") {
		t.Fatalf("row not protected: %q", row.Blob)
	}
	if key, err = s.ReadAPIKey(ctx, "src", "acct", "prov", "route"); err != nil || string(key) != "sk-live-123" {
		t.Fatalf("second read: %q %v", key, err)
	}
	if err := s.DeleteAPIKey(ctx, "src"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.materialRead("src"); found {
		t.Fatal("row survived delete")
	}
}
