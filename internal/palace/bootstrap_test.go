package palace

// bootstrap_test.go — targeted regression support for scoped Palace
// bootstrap's Gormlin-native surface: the handoff content-range chase, limit
// bounds, archived exclusion, deterministic ordering, per-role provenance and
// the no-write invariant. None of this exists in the earlier implementation
// (bootstrap.go and bootstrap_assemble.go carry no provenance header), so
// these tests have no counterpart to port.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// truncateFixtureSnapshot corrupts one database's durable bytes on disk, the
// same technique the ported unreadable-database test uses: truncate after
// the catalog already names the database, so AcquireView finds a catalogued
// name whose bytes fail to decode.
func truncateFixtureSnapshot(t *testing.T, dir, database string) {
	t.Helper()
	if err := os.Truncate(filepath.Join(dir, database+".gob"), 10); err != nil {
		t.Fatalf("truncate %s: %v", database, err)
	}
}

func TestBootstrap_HandoffUnderBoundReturnsCompleteRange(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "handoff")
	mustSaveMemory(t, store, "handoff", "letter", "short handoff body")
	svc := NewBootstrapService(store, nil, slog.Default())

	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Handoff: "handoff"}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if resp.Handoff == nil {
		t.Fatal("resp.Handoff is nil")
	}
	r := resp.Handoff.Range
	if !r.Complete || !r.EOF || r.Partial {
		t.Errorf("range = %+v, want complete/eof true and partial false", r)
	}
	if r.TotalBytes != len("short handoff body") || r.ReturnedBytes != r.TotalBytes || r.NextOffset != r.TotalBytes {
		t.Errorf("range byte accounting = %+v", r)
	}
	sum := sha256.Sum256([]byte("short handoff body"))
	if want := hex.EncodeToString(sum[:]); r.SHA256 != want {
		t.Errorf("sha256 = %s, want %s", r.SHA256, want)
	}
}

func TestBootstrap_HandoffOverBoundReturnsPartialRange(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "handoff")
	body := strings.Repeat("a", seam.PalaceBootstrapMaxHandoffBytes+37)
	mustSaveMemory(t, store, "handoff", "letter", body)
	svc := NewBootstrapService(store, nil, slog.Default())

	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Handoff: "handoff"}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	r := resp.Handoff.Range
	if r.Complete || r.EOF || !r.Partial {
		t.Errorf("range = %+v, want complete/eof false and partial true", r)
	}
	if r.ReturnedBytes != seam.PalaceBootstrapMaxHandoffBytes {
		t.Errorf("returned_bytes = %d, want %d (single-byte runes cut exactly at the bound)", r.ReturnedBytes, seam.PalaceBootstrapMaxHandoffBytes)
	}
	if r.TotalBytes != len(body) {
		t.Errorf("total_bytes = %d, want %d", r.TotalBytes, len(body))
	}
	if len(resp.Handoff.Content) != seam.PalaceBootstrapMaxHandoffBytes {
		t.Errorf("returned content length = %d, want %d", len(resp.Handoff.Content), seam.PalaceBootstrapMaxHandoffBytes)
	}
	sum := sha256.Sum256([]byte(body))
	if want := hex.EncodeToString(sum[:]); r.SHA256 != want {
		t.Errorf("sha256 = %s, want the FULL content's digest %s (not just the returned chunk)", r.SHA256, want)
	}
}

func TestUtf8SafeCut_NeverSplitsAMultiByteRune(t *testing.T) {
	// U+00E9 (é) is two bytes; force the cut exactly inside it.
	s := strings.Repeat("a", 9) + "é"
	cut := utf8SafeCut(s, 10)
	if cut != strings.Repeat("a", 9) {
		t.Fatalf("utf8SafeCut = %q, want the 9 leading ascii bytes only", cut)
	}
	if !strings.HasPrefix(s, cut) {
		t.Fatalf("utf8SafeCut result is not a prefix of the source")
	}
}

func TestBootstrap_LimitsClampIntoRange(t *testing.T) {
	store := newBootstrapFixture(t, "main")
	svc := NewBootstrapService(store, nil, slog.Default())
	tooHigh := seam.PalaceBootstrapMaxRoleLimit + 1
	resp, err := svc.Bootstrap(context.Background(), seam.PalaceBootstrapRequest{
		Scope: &seam.PalaceBootstrapScope{Personal: "main"}, SessionLimit: &tooHigh,
	})
	if err != nil || resp.Scope.Personal != "main" {
		t.Fatalf("bootstrap with oversized limit = %+v, %v", resp, err)
	}

	negative := -1
	resp, err = svc.Bootstrap(context.Background(), seam.PalaceBootstrapRequest{
		Scope: &seam.PalaceBootstrapScope{Personal: "main"}, RecentLimit: &negative,
	})
	if err != nil || resp.Scope.Personal != "main" {
		t.Fatalf("bootstrap with negative limit = %+v, %v", resp, err)
	}
}

// TestBootstrap_ExplicitZeroLimitDiffersFromUnsupplied: an explicit 0 means
// "no entries from this arm" and still succeeds; omitting the field takes the
// stated default.
func TestBootstrap_ExplicitZeroLimitDiffersFromUnsupplied(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "project")
	mustSaveMemory(t, store, "project", "a", "one")
	mustSaveMemory(t, store, "project", "b", "two")
	svc := NewBootstrapService(store, nil, slog.Default())

	zero := 0
	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{
		Scope: &seam.PalaceBootstrapScope{Project: "project"}, ProjectLimit: &zero,
	})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if len(resp.Project) != 0 {
		t.Errorf("project stubs = %v, want none for an explicit project_limit=0", resp.Project)
	}
	available := false
	for _, role := range resp.Roles {
		if role.Role == "project" {
			available = role.Available
		}
	}
	if !available {
		t.Error("project role reported unavailable for an explicit zero limit; the database was read fine, it just returned nothing")
	}

	def, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Project: "project"}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if len(def.Project) != 2 {
		t.Errorf("project stubs with no limit supplied = %d, want the contract default (2 available, default cap 6)", len(def.Project))
	}
}

func TestBootstrap_ArchivedRecordsExcludedFromEveryArm(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "project")
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: "archived-1", Database: "project", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "archived entry", Content: "x", Archived: true},
	}); err != nil {
		t.Fatalf("MutateMemory: %v", err)
	}
	mustSaveMemory(t, store, "project", "visible entry", "y")
	svc := NewBootstrapService(store, nil, slog.Default())

	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Project: "project"}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if len(resp.Project) != 1 || resp.Project[0].Subject != "visible entry" {
		t.Errorf("project stubs = %+v, want exactly the one non-archived entry", resp.Project)
	}
}

func TestBootstrap_ProjectArmOrdersNewestUpdatedFirst(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "project")
	mustSaveMemory(t, store, "project", "first", "1")
	mustSaveMemory(t, store, "project", "second", "2")
	mustSaveMemory(t, store, "project", "third", "3")
	svc := NewBootstrapService(store, nil, slog.Default())

	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Project: "project"}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if len(resp.Project) != 3 {
		t.Fatalf("project stubs = %d, want 3", len(resp.Project))
	}
	got := []string{resp.Project[0].Subject, resp.Project[1].Subject, resp.Project[2].Subject}
	want := []string{"third", "second", "first"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("project order = %v, want %v (newest updated_at first)", got, want)
		}
	}
}

func TestBootstrap_RoleProvenanceMatchesCurrentGeneration(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "project")
	mustSaveMemory(t, store, "project", "a", "one")
	svc := NewBootstrapService(store, nil, slog.Default())

	resp, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Project: "project"}})
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	gen, err := store.CurrentGeneration(ctx, "project")
	if err != nil {
		t.Fatalf("CurrentGeneration: %v", err)
	}
	var prov *seam.PalaceBootstrapProvenance
	for _, role := range resp.Roles {
		if role.Role == "project" {
			prov = role.Provenance
		}
	}
	if prov == nil {
		t.Fatal("project role carries no provenance")
	}
	if prov.Database != "project" || prov.Digest != gen.Digest || prov.Sequence != gen.Sequence {
		t.Errorf("provenance = %+v, want database=project digest=%s sequence=%d", prov, gen.Digest, gen.Sequence)
	}
}

// TestBootstrap_NeverWritesAnything witnesses the seam's core rule at unit
// scale: a projection never writes. Bootstrap must leave the read memory
// byte-identical, including its access counters.
func TestBootstrap_NeverWritesAnything(t *testing.T) {
	ctx := context.Background()
	store := newBootstrapFixture(t, "project")
	saved := mustSaveMemory(t, store, "project", "a", "one")
	svc := NewBootstrapService(store, nil, slog.Default())

	before, err := store.Get(ctx, "project", saved.ID)
	if err != nil {
		t.Fatalf("Get(before): %v", err)
	}
	if _, err := svc.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: &seam.PalaceBootstrapScope{Project: "project"}}); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	after, err := store.Get(ctx, "project", saved.ID)
	if err != nil {
		t.Fatalf("Get(after): %v", err)
	}
	if !before.UpdatedAt.Equal(after.UpdatedAt) || before.AccessCount != after.AccessCount || before.Content != after.Content {
		t.Errorf("bootstrap mutated the memory it read: before=%+v after=%+v", before, after)
	}
}
