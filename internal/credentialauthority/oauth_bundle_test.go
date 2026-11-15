package credentialauthority

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// The injected protector and plaintext fixture envelopes never call a platform
// keychain, DPAPI or provider. These exercise settings publication/selection.
func fixtureOAuthStore(t *testing.T) (*OAuthBundleStore, string) {
	t.Helper()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewOAuthBundleStore(h, nil)
	s.protect = func(_ string, data []byte) (string, error) { return string(data), nil }
	t.Cleanup(func() { _ = s.Close() })
	return s, root
}
func fixtureOAuthCoordinate() OAuthCoordinate {
	return OAuthCoordinate{SourceID: "source", AccountID: "account", Provider: "anthropic", Route: providerconfig.RouteTypeAnthropicSubscriptionMessages, Locator: "file:fixture"}
}

func TestOAuthBundleRestartAdoptionAndExternalSelection(t *testing.T) {
	s, _ := fixtureOAuthStore(t)
	c := fixtureOAuthCoordinate()
	baseline := [32]byte{1}
	discovery := c
	discovery.SourceID = "discovery"
	discovery.AccountID = ""
	discovery.Discovery = true
	if err := s.Retain(discovery, baseline, []byte("fixture-first")); err != nil {
		t.Fatal(err)
	}
	reopened := NewOAuthBundleStore(s.homes, nil)
	reopened.protect = s.protect
	defer reopened.Close()
	got, err := reopened.Load(c, baseline)
	if err != nil || string(got) != "fixture-first" {
		t.Fatal("discovery session did not survive restart/adoption")
	}
	clear(got)
	if err = reopened.Retain(c, baseline, []byte("fixture-next")); err != nil {
		t.Fatal(err)
	}
	sibling := c
	sibling.AccountID = "sibling"
	sibling.SourceID = "sibling-source"
	got, err = reopened.Load(sibling, baseline)
	if err != nil || string(got) != "fixture-next" {
		t.Fatal("same explicitly selected store did not share newest lineage")
	}
	clear(got)
	got, err = reopened.Load(c, [32]byte{2})
	if err != nil || len(got) != 0 {
		t.Fatal("old retained pair overrode a different external login")
	}
	doc, err := reopened.readOAuthRows()
	if err != nil || len(doc.Rows) != 2 || doc.Rows[0].Coordinate != discovery || doc.Rows[1].Coordinate != c {
		t.Fatal("exact coordinates/sibling row preservation lost")
	}
}

func TestOAuthBundleFailedSaveKeepsReturnedPair(t *testing.T) {
	s, root := fixtureOAuthStore(t)
	c := fixtureOAuthCoordinate()
	baseline := [32]byte{1}
	// Stop background timing; exercise the identical pending publication directly.
	s.once.Do(func() { close(s.stop) })
	path := filepath.Join(root, "settings.json")
	if err := os.WriteFile(path, []byte("invalid fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	input := []byte("fixture-rotated")
	if err := s.Retain(c, baseline, input); err == nil {
		t.Fatal("invalid settings reported durable")
	}
	clear(input)
	got, err := s.Load(c, baseline)
	if err != nil || string(got) != "fixture-rotated" {
		t.Fatal("failed publication lost copied result")
	}
	clear(got)
	if err = os.WriteFile(path, []byte(`{"unrelated":{"keep":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = NewOAuthBundleStore(s.homes, nil).Load(c, baseline)
	if err != nil || string(got) != "fixture-rotated" {
		t.Fatal("recovered publication did not survive restart")
	}
	clear(got)
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte("unrelated")) {
		t.Fatal("unrelated settings lost")
	}
}

func TestOAuthBundleDoesNotCrossProfilesOrStoreKinds(t *testing.T) {
	s, _ := fixtureOAuthStore(t)
	c := fixtureOAuthCoordinate()
	baseline := [32]byte{1}
	if err := s.Retain(c, baseline, []byte("fixture-private")); err != nil {
		t.Fatal(err)
	}
	other, _ := fixtureOAuthStore(t)
	if data, err := other.Load(c, baseline); err != nil || len(data) != 0 {
		t.Fatal("session crossed profile")
	}
	c.Locator = "keychain:fixture"
	if data, err := s.Load(c, baseline); err != nil || len(data) != 0 {
		t.Fatal("session crossed vendor store kind")
	}
}
