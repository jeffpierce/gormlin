package credentialauthority

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

// Plain synthetic payloads avoid touching any platform keychain in these tests.
func fixturePreparedMaterial(t *testing.T) (*ProtectedMaterialStore, *PreparedMaterial) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewProtectedMaterialStore(h)
	blob, err := encodeMaterial("source", "account", "provider", "route", []byte("fixture-key"))
	if err != nil {
		t.Fatal(err)
	}
	m := &PreparedMaterial{owner: s, prior: MaterialSnapshot{sourceID: "source", owner: s, captured: true}, row: materialRow{SourceID: "source", AccountID: "account", ProviderID: "provider", RouteTypeID: "route", Blob: blob}, key: []byte("fixture-key")}
	return s, m
}

func TestPreparedMaterialIsPrivateUntilJoinedPublication(t *testing.T) {
	s, m := fixturePreparedMaterial(t)
	defer m.Discard()
	ctx := context.Background()
	if _, found, err := s.materialRead("source"); err != nil || found {
		t.Fatal("preparation published material")
	}
	view := m.ObservationContext(ctx)
	key, err := s.ReadAPIKey(view, "source", "account", "provider", "route")
	if err != nil || string(key) != "fixture-key" {
		t.Fatal("candidate view unavailable")
	}
	zeroMaterial(key)
	if _, err = s.ReadAPIKey(view, "source", "other-account", "provider", "route"); err == nil {
		t.Fatal("wrong account accepted")
	}
	other, otherCandidate := fixturePreparedMaterial(t)
	defer otherCandidate.Discard()
	if _, err = other.ReadAPIKey(view, "source", "account", "provider", "route"); err == nil {
		t.Fatal("wrong profile accepted")
	}
	sections := map[string]any{"config": map[string]string{"fixture": "joined"}, "credentials": map[string]string{"fixture": "joined"}}
	if err = m.Join(sections, func() error { return s.db.Settings.WriteSections(sections) }); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.materialRead("source"); err != nil || !found {
		t.Fatal("joined material absent")
	}
	if len(m.key) != 0 {
		t.Fatal("settled plaintext retained")
	}
}

func TestPreparedMaterialFailureAndCASPreserveActiveRow(t *testing.T) {
	s, m := fixturePreparedMaterial(t)
	defer m.Discard()
	fail := errors.New("fixture publication failure")
	if err := m.Join(map[string]any{}, func() error { return fail }); !errors.Is(err, fail) {
		t.Fatal("failure lost")
	}
	if _, found, err := s.materialRead("source"); err != nil || found {
		t.Fatal("failed publication changed active row")
	}
	if err := s.db.Settings.Write(materialSection, materialDoc{Rows: []materialRow{{SourceID: "source", AccountID: "other", Blob: []byte("fixture-concurrent")}}}); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := m.Join(map[string]any{}, func() error { called = true; return nil }); err == nil || called {
		t.Fatal("material CAS did not fence publication")
	}
}

func TestPreparedMaterialPendingRetainsThenReconciles(t *testing.T) {
	s, m := fixturePreparedMaterial(t)
	sections := map[string]any{}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("fixture panic absent")
			}
		}()
		_ = m.Join(sections, func() error {
			if err := s.db.Settings.WriteSections(sections); err != nil {
				t.Fatal(err)
			}
			panic("fixture after publication")
		})
	}()
	m.MarkPending()
	m.Discard()
	if m.closed {
		t.Fatal("uncertain material discarded")
	}
	if err := m.Reconcile(true); err != nil {
		t.Fatal(err)
	}
	m.Discard()
	if !m.closed || m.owner != nil || len(m.key) != 0 || len(m.row.Blob) != 0 {
		t.Fatal("settled candidate retained")
	}
}

func TestPreparedMaterialOverrideAndSerializationRefused(t *testing.T) {
	s, m := fixturePreparedMaterial(t)
	defer m.Discard()
	if _, err := json.Marshal(m); err == nil {
		t.Fatal("candidate serialized")
	}
	if strings.Contains(fmt.Sprintf("%+v %#v", m, m), "fixture-key") {
		t.Fatal("candidate formatted secret")
	}
	if err := s.db.Files.WriteJSON(settingsfile.Override, map[string]any{materialSection: materialDoc{Rows: []materialRow{}}}); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := m.Join(map[string]any{}, func() error { called = true; return nil }); err == nil || called {
		t.Fatal("material override silently shadowed publication")
	}
}
