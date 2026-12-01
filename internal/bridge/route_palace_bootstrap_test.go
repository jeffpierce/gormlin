package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type bootstrapDenyNetwork struct{}

func (bootstrapDenyNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("synthetic bootstrap witness denies network")
}

func sendBootstrapWire(t *testing.T, service seam.PalaceBootstrapService, payload string) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "bootstrap-fixture", PrincipalID: "synthetic", HostID: "fixture"}, Lanes: NewLanes(nil), PalaceBootstrap: service})
	raw, err := json.Marshal(map[string]any{"schema_version": SchemaPalaceBootstrap, "correlation_id": "synthetic-bootstrap", "payload": json.RawMessage(payload)})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(KindQuery), raw)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("bootstrap bridge did not reply")
	return postedMessage{}
}

func bootstrapWireReply(t *testing.T, post postedMessage) seam.PalaceBootstrapResponse {
	t.Helper()
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("bootstrap returned refusal: %#v", post.payload)
	}
	reply, ok := outer.Inner.(seam.PalaceBootstrapResponse)
	if !ok || outer.SchemaVersion != SchemaPalaceBootstrap {
		t.Fatalf("wrong bootstrap reply: %#v", outer)
	}
	return reply
}

func bootstrapFileHashes(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	hashes := map[string][32]byte{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hashes[path] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hashes
}

// This exercises the real bridge and real Palace service over disposable bytes.
// It proves route/refusal/provenance/read-only behavior, not a desktop UI witness.
func TestPalaceBootstrapBridgeSyntheticOrientation(t *testing.T) {
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport = bootstrapDenyNetwork{}
	http.DefaultClient = &http.Client{Transport: bootstrapDenyNetwork{}}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = oldTransport, oldClient })
	ctx := context.Background()
	dir := t.TempDir()
	store, err := palace.Open(ctx, dir, "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Set(ctx, "fixture", seam.PalaceMemory{MemoryType: "note", Subject: "Synthetic handoff", Content: strings.Repeat("x", 65540)})
	if err != nil {
		t.Fatal(err)
	}
	roles := &seam.PalaceBootstrapScope{Personal: "fixture", Shared: "fixture", About: "fixture", Project: "fixture", Sessions: "fixture", Handoff: "fixture"}
	_, err = store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: "synthetic", Databases: []string{"fixture"}, Roles: roles}})
	if err != nil {
		t.Fatal(err)
	}
	service := palace.NewBootstrapService(store, store, nil)
	before := bootstrapFileHashes(t, dir)
	reply := bootstrapWireReply(t, sendBootstrapWire(t, service, `{"profile":"synthetic","session_limit":0}`))
	if !reply.Complete || reply.Scope != *roles || reply.Profile != "synthetic" || reply.ProfileRevision == 0 {
		t.Fatalf("profile route: %+v", reply)
	}
	if len(reply.Sessions) != 0 || len(reply.Roles) != 6 {
		t.Fatalf("limits/roles: %+v", reply)
	}
	if reply.Handoff == nil || reply.Handoff.ID != saved.ID || !reply.Handoff.Range.Partial || reply.Handoff.Range.ReturnedBytes != 65536 {
		t.Fatalf("bounded handoff: %+v", reply.Handoff)
	}
	for _, role := range reply.Roles {
		if !role.Available || role.Provenance == nil || role.Provenance.Database != "fixture" || role.Provenance.Digest == "" {
			t.Fatalf("role provenance: %+v", role)
		}
	}
	missing := bootstrapWireReply(t, sendBootstrapWire(t, service, `{"profile":"synthetic","scope":{"shared":"missing_fixture"}}`))
	if missing.Complete || missing.Scope.Shared != "missing_fixture" || missing.Handoff == nil {
		t.Fatalf("partial route: %+v", missing)
	}
	for _, payload := range []string{`{}`, `{"profile":"not_configured"}`, `{"scope":{"personl":"fixture"}}`} {
		if _, ok := sendBootstrapWire(t, service, payload).payload.(errorPayload); !ok {
			t.Fatalf("invalid request succeeded: %s", payload)
		}
	}
	clamped := bootstrapWireReply(t, sendBootstrapWire(t, service, `{"scope":{"personal":"fixture"},"recent_limit":26}`))
	if len(clamped.LimitAdjustments) != 1 || clamped.LimitAdjustments[0] != (seam.PalaceLimitAdjustment{Parameter: "recent", Requested: 26, Applied: 25}) {
		t.Fatalf("out-of-range recent limit was not reported as clamped: %+v", clamped.LimitAdjustments)
	}
	if !reflect.DeepEqual(before, bootstrapFileHashes(t, dir)) {
		t.Fatal("orientation changed durable fixture bytes")
	}
	updated, err := store.Set(ctx, "fixture", seam.PalaceMemory{ID: saved.ID, MemoryType: "note", Subject: "Synthetic handoff updated", Content: "new fixture body"})
	if err != nil {
		t.Fatal(err)
	}
	next := bootstrapWireReply(t, sendBootstrapWire(t, service, `{"scope":{"handoff":"fixture"}}`))
	if next.Handoff == nil || next.Handoff.Subject != updated.Subject {
		t.Fatalf("refresh missing: %+v", next)
	}
	var oldDigest, newDigest string
	for _, role := range reply.Roles {
		if role.Role == "handoff" {
			oldDigest = role.Provenance.Digest
		}
	}
	for _, role := range next.Roles {
		if role.Role == "handoff" && role.Provenance != nil {
			newDigest = role.Provenance.Digest
		}
	}
	if oldDigest == newDigest || newDigest == "" {
		t.Fatal("fresh bootstrap did not expose the changed generation")
	}
	// A valid handoff can require six JSON bytes for each one-byte control.
	// The old 256 KiB bridge cap rejected this after the service succeeded.
	_, err = store.Set(ctx, "fixture", seam.PalaceMemory{ID: saved.ID, MemoryType: "note", Subject: "Escaped synthetic handoff", Content: strings.Repeat("\x01", 65536)})
	if err != nil {
		t.Fatal(err)
	}
	escapedBefore := bootstrapFileHashes(t, dir)
	escaped := bootstrapWireReply(t, sendBootstrapWire(t, service, `{"profile":"synthetic"}`))
	encoded, err := json.Marshal(escaped)
	if err != nil {
		t.Fatal(err)
	}
	if !escaped.Complete || escaped.Handoff == nil || escaped.Handoff.Range.ReturnedBytes != 65536 || len(encoded) <= 256<<10 || len(encoded) > seam.PalaceBootstrapMaxReplyBytes {
		t.Fatalf("escaped handoff reply refused or malformed: complete=%t bytes=%d handoff=%+v", escaped.Complete, len(encoded), escaped.Handoff)
	}
	if !reflect.DeepEqual(escapedBefore, bootstrapFileHashes(t, dir)) {
		t.Fatal("escaped orientation changed durable fixture bytes")
	}
}
