package credentialauthority

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/siwc"
)

func TestSIWCStoreProtectedRoundTripAndSignOut(t *testing.T) {
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	store := NewSIWCStore(h)
	ctx := context.Background()
	unlock, err := store.acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := store.read()
	if err != nil {
		unlock()
		t.Fatal(err)
	}
	if err = store.hostID(&doc); err != nil {
		unlock()
		t.Fatal(err)
	}
	hostID := doc.HostID
	checkHostURN(t, hostID)
	sample := siwc.Session{AccessToken: "fake-access-only", RefreshToken: "fake-refresh-only", ClientID: "fake-client", Subject: "fake-subject", ExpiresAt: time.Now().Add(time.Hour), Scopes: []string{"chatgpt.tokens.use.direct"}}
	err = store.save(doc, "source-a", sample)
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	var raw json.RawMessage
	if _, err = h.Settings.ReadStored(siwcSection, &raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), sample.AccessToken) || strings.Contains(string(raw), sample.RefreshToken) {
		t.Fatal("session appeared in settings plaintext")
	}
	loaded, err := store.Load(ctx, "source-a")
	if err != nil || loaded.RefreshToken != sample.RefreshToken {
		t.Fatalf("protected session read failed: %v", err)
	}
	doc, err = store.read()
	if err != nil || doc.HostID != hostID {
		t.Fatalf("host ID changed: %v", err)
	}
	if err = store.Remove(ctx, "source-a"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Load(ctx, "source-a"); err == nil {
		t.Fatal("signed-out session remained readable")
	}
}

func checkHostURN(t *testing.T, value string) {
	t.Helper()
	id, err := uuid.Parse(value)
	if err != nil || id.Version() != 4 || id.URN() != value {
		t.Fatal("expected a canonical UUIDv4 URN")
	}
}

func TestSIWCHostIDMigration(t *testing.T) {
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	store := NewSIWCStore(h)
	legacy := strings.Repeat("ab", 32)
	doc := siwcDocument{HostID: legacy, Rows: []siwcRow{{SourceID: "registered"}}}
	if err := store.hostID(&doc); err != nil || doc.HostID != legacy {
		t.Fatal("registered host ID changed")
	}
	doc.Rows = nil
	if err := store.hostID(&doc); err != nil {
		t.Fatal(err)
	}
	checkHostURN(t, doc.HostID)
	reopened := NewSIWCStore(h)
	saved, err := reopened.read()
	if err != nil || saved.HostID != doc.HostID || reopened.hostID(&saved) != nil || saved.HostID != doc.HostID {
		t.Fatal("repaired host ID was not retained")
	}
}
