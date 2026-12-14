package palace

// crosslink_mutation_test.go — targeted regression cover for the crosslink
// command's wire contract and for the two expensive failures it exists to
// prevent: a crosslink write that moves a per-database snapshot, and a lost
// reply that turns a retry into a second row.
//
// Gormlin-native; nothing ported. The earlier cross-edge tests
// assert through DBManager/Engine, which the seam
// does not have, so they are not carried over: covered by these
// value-level assertions through seam.PalaceCrosslinkMutationService, the same
// surface the tool calls.
//
// Everything here runs against a fresh temporary store (the first
// fixture). Nothing reads the live profile.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crosslinkOpen opens a store on dir and closes it when the test ends. Every
// store this file opens is closed: an open store can still write dir after the
// test body returns (the citation sweep and its retry loop write the catalog,
// _gormlin-meta.gob, on a goroutine), which races t.TempDir's removal and fails
// the test with "directory not empty". Close stops that work.
func crosslinkOpen(t *testing.T, ctx context.Context, dir string) *Store {
	t.Helper()
	store, err := Open(ctx, dir, "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func crosslinkFixture(t *testing.T) (context.Context, *Store, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store := crosslinkOpen(t, ctx, dir)
	citationCreateDatabase(t, store, "vault")
	citationSaveMemory(t, ctx, store, "m1", "prime", 0, "", "prime root", "body")
	citationSaveMemory(t, ctx, store, "m2", "vault", 0, "", "vault root", "body")
	return ctx, store, dir
}

func crosslinkLink(commandID string, revision uint64, strength float64) seam.PalaceCrosslinkMutation {
	value := strength
	return seam.PalaceCrosslinkMutation{CommandID: commandID, Action: "link", SourceDB: "prime", SourceID: 1,
		TargetDB: "vault", TargetID: 1, RelationType: RelationRelatesTo,
		Strength: &value}
}

func crosslinkUnlink(commandID string, revision uint64) seam.PalaceCrosslinkMutation {
	return seam.PalaceCrosslinkMutation{CommandID: commandID, Action: "unlink", SourceDB: "prime", SourceID: 1,
		TargetDB: "vault", TargetID: 1, RelationType: RelationRelatesTo}
}

func crosslinkCause(t *testing.T, err error) (seam.Code, string) {
	t.Helper()
	typed, ok := err.(seam.TypedError)
	if !ok {
		t.Fatalf("expected a typed error, got %v", err)
	}
	return typed.Code, typed.UnderlyingCause.Type
}

// TestCrosslinkLinkPersistsRevisionAndLeavesSnapshotsUntouched is the core
// promise: the row and the revision survive a cold reopen, and neither
// per-database snapshot file is rewritten by a crosslink write.
func TestCrosslinkLinkPersistsRevisionAndLeavesSnapshotsUntouched(t *testing.T) {
	ctx, store, dir := crosslinkFixture(t)
	primeBefore, err := os.ReadFile(filepath.Join(dir, "prime.gob"))
	if err != nil {
		t.Fatal(err)
	}
	vaultBefore, err := os.ReadFile(filepath.Join(dir, "vault.gob"))
	if err != nil {
		t.Fatal(err)
	}

	receipt, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.75))
	if err != nil {
		t.Fatalf("MutateCrosslink(link): %v", err)
	}
	if receipt.Added != 1 || receipt.Removed != 0 || receipt.CrosslinkRevision != 1 ||
		receipt.AlreadyPresent || receipt.SavedAt == "" {
		t.Fatalf("unexpected link receipt: %+v", receipt)
	}
	if receipt.StoredStrength != nil {
		t.Fatalf("an in-range strength must not report a clamp: %+v", receipt.StoredStrength)
	}

	primeAfter, err := os.ReadFile(filepath.Join(dir, "prime.gob"))
	if err != nil {
		t.Fatal(err)
	}
	vaultAfter, err := os.ReadFile(filepath.Join(dir, "vault.gob"))
	if err != nil {
		t.Fatal(err)
	}
	if string(primeBefore) != string(primeAfter) || string(vaultBefore) != string(vaultAfter) {
		t.Fatal("a crosslink write rewrote a per-database snapshot")
	}

	reopened := crosslinkOpen(t, ctx, dir)
	reopened.mu.Lock()
	state := reopened.crosslinkStateLocked()
	rows, revision, next := state.count(), state.revision, state.nextID
	var stored CrossDBEdge
	if len(state.edges) == 1 && state.edges[0] != nil {
		stored = *state.edges[0]
	}
	reopened.mu.Unlock()
	if rows != 1 || revision != 1 || next != 2 {
		t.Fatalf("cold reopen lost crosslink state: rows=%d revision=%d next=%d", rows, revision, next)
	}
	if stored.SourceDB != "prime" || stored.TargetDB != "vault" || stored.RelationType != RelationRelatesTo ||
		stored.Class != EdgeClassSemantic || stored.Strength != 0.75 || stored.CreatedBy != crosslinkCommandPath ||
		stored.ID != 1 {
		t.Fatalf("cold reopen changed the stored row: %+v", stored)
	}
}

// A repeated command returns its original result; changing its payload must
// conflict even when a row with the same tuple still exists.
func TestCrosslinkRepeatedCommandIDReplaysOrConflicts(t *testing.T) {
	ctx, store, dir := crosslinkFixture(t)
	first, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.5))
	if err != nil {
		t.Fatalf("MutateCrosslink(link): %v", err)
	}
	// This is the canonical payload persisted before the request omitted class.
	const oldPayload = `{"command_id":"c1","action":"link","source_db":"prime","source_id":1,"target_db":"vault","target_id":1,"relation_type":"relates_to","class":1,"strength":0.5,"bidirectional":false}`
	key := crosslinkReplayKey{SourceDB: "prime", TargetDB: "vault", CommandID: "c1"}
	if got, want := store.crosslinks.replay[key].RequestDigest, fmt.Sprintf("%x", sha256.Sum256([]byte(oldPayload))); got != want {
		t.Fatalf("persisted replay digest = %s, historical digest = %s", got, want)
	}
	store = crosslinkOpen(t, ctx, dir)
	again, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.5))
	if err != nil || again.Added != first.Added || again.SavedAt != first.SavedAt || again.CrosslinkRevision != first.CrosslinkRevision {
		t.Fatalf("replay changed original result: %+v %v", again, err)
	}
	if _, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.9)); err == nil {
		t.Fatal("changed payload reused an existing command")
	}
}

func TestCrosslinkAnnotationSurvivesReopenAndUnlinks(t *testing.T) {
	ctx, store, dir := crosslinkFixture(t)
	link := crosslinkLink("annotation", 0, 0.5)
	link.RelationType = "superseded_by" // Inverse display name, not an authority relation.
	added, err := store.MutateCrosslink(ctx, link)
	if err != nil || added.Added != 1 || added.Class != int(EdgeClassUnclassified) {
		t.Fatalf("annotation link = %+v, %v", added, err)
	}

	store = crosslinkOpen(t, ctx, dir)
	service := NewCrosslinkService(store, store, slog.Default())
	page, err := service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: link.SourceDB, MemoryID: link.SourceID})
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Class != int(EdgeClassUnclassified) || page.Rows[0].RelationType != link.RelationType {
		t.Fatalf("annotation query after reopen = %+v, %v", page, err)
	}
	follow, err := service.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{
		Database: link.SourceDB, MemoryID: link.SourceID, Databases: []string{link.SourceDB, link.TargetDB},
	})
	if err != nil || len(follow.Rows) != 1 || follow.Rows[0].Class != int(EdgeClassUnclassified) || follow.Rows[0].RelationType != link.RelationType {
		t.Fatalf("annotation follow after reopen = %+v, %v", follow, err)
	}
	unlink := crosslinkUnlink("remove-annotation", 1)
	unlink.RelationType = link.RelationType
	removed, err := store.MutateCrosslink(ctx, unlink)
	if err != nil || removed.Removed != 1 || removed.Class != int(EdgeClassUnclassified) {
		t.Fatalf("annotation unlink = %+v, %v", removed, err)
	}
}

// TestCrosslinkAlreadyPresentAppliesNothing proves the third outcome: the exact
// tuple exists, so nothing is written, the revision does not move, and the
// existing row's handle and creation time are reported.
func TestCrosslinkAlreadyPresentAppliesNothing(t *testing.T) {
	ctx, store, _ := crosslinkFixture(t)
	if _, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.5)); err != nil {
		t.Fatalf("MutateCrosslink(link): %v", err)
	}
	receipt, err := store.MutateCrosslink(ctx, crosslinkLink("c2", 1, 0.5))
	if err != nil {
		t.Fatalf("MutateCrosslink(already present): %v", err)
	}
	if !receipt.AlreadyPresent || receipt.Added != 0 || receipt.CrosslinkRevision != 1 ||
		receipt.ExistingID != 1 || receipt.ExistingCreatedAt == "" {
		t.Fatalf("unexpected already-present receipt: %+v", receipt)
	}
	store.mu.Lock()
	rows := store.crosslinkStateLocked().count()
	store.mu.Unlock()
	if rows != 1 {
		t.Fatalf("an already-present link wrote a row: rows=%d", rows)
	}
}

// TestCrosslinkUnlinkExactTupleAndZeroRemoval proves an unlink removes the exact
// tuple, advances the revision once, and that a zero-removal unlink refuses
// instead of reporting success.
func TestCrosslinkUnlinkExactTupleAndZeroRemoval(t *testing.T) {
	ctx, store, _ := crosslinkFixture(t)
	if _, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.5)); err != nil {
		t.Fatalf("MutateCrosslink(link): %v", err)
	}

	// A different class at the same pair is a different fact and must not be
	// removed by this unlink; it also cannot be written through this surface,
	// so it is placed directly in the cloned state the way the citation repair
	// will.
	store.mu.Lock()
	candidate, cloneErr := store.crosslinkStateLocked().clone()
	if cloneErr != nil {
		store.mu.Unlock()
		t.Fatal(cloneErr)
	}
	candidate.appendRow(&CrossDBEdge{SourceDB: "prime", SourceID: 1, TargetDB: "vault", TargetID: 1,
		RelationType: RelationRelatesTo, Class: EdgeClassCitation, Strength: 1, CreatedBy: "palace.citations.repair"})
	commitErr := store.commitCrosslinkStateLocked(candidate)
	store.mu.Unlock()
	if commitErr != nil {
		t.Fatal(commitErr)
	}

	receipt, err := store.MutateCrosslink(ctx, crosslinkUnlink("c2", 1))
	if err != nil {
		t.Fatalf("MutateCrosslink(unlink): %v", err)
	}
	if receipt.Removed != 1 || receipt.Added != 0 || receipt.CrosslinkRevision != 2 {
		t.Fatalf("unexpected unlink receipt: %+v", receipt)
	}
	store.mu.Lock()
	remainingState, cloneErr := store.crosslinkStateLocked().clone()
	store.mu.Unlock()
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}
	remaining := remainingState.edges
	if len(remaining) != 1 || remaining[0].Class != EdgeClassCitation {
		t.Fatalf("unlink removed the wrong class: %+v", remaining)
	}

	if _, err := store.MutateCrosslink(ctx, crosslinkUnlink("c3", 2)); err == nil {
		t.Fatal("a zero-removal unlink must refuse")
	} else if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != "crosslink_row_missing" {
		t.Fatalf("unexpected zero-removal refusal: %s / %s", code, cause)
	}
}

// TestCrosslinkStoredStrengthAboveOneKeepsTheStoredNumber is the strength clamp at the
// write boundary: the row keeps the exact number, the receipt reports it, and
// the one clamp reads confidence 1.
func TestCrosslinkStoredStrengthAboveOneKeepsTheStoredNumber(t *testing.T) {
	ctx, store, _ := crosslinkFixture(t)
	receipt, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 2.5))
	if err != nil {
		t.Fatalf("MutateCrosslink(link): %v", err)
	}
	if receipt.StoredStrength == nil || *receipt.StoredStrength != 2.5 {
		t.Fatalf("the receipt must preserve the exact stored strength: %+v", receipt.StoredStrength)
	}
	if confidence, clamped := liftConfidenceFromStrength(2.5); confidence != 1 || !clamped {
		t.Fatalf("the strength clamp must read confidence 1: %v %v", confidence, clamped)
	}
	store.mu.Lock()
	cloned, cloneErr := store.crosslinkStateLocked().clone()
	store.mu.Unlock()
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}
	rows := cloned.edges
	if len(rows) != 1 || rows[0].Strength != 2.5 {
		t.Fatalf("the stored row must keep the number it was written with: %+v", rows)
	}
}
