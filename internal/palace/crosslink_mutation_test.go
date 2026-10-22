package palace

// crosslink_mutation_test.go — targeted regression cover for the crosslink
// command's wire contract and for the two expensive failures it exists to
// prevent: a crosslink write that moves a per-database snapshot, and a lost
// reply that turns a retry into a second row.
//
// W-native; no quarry provenance. The quarry's dbmanager_cross_test.go and
// dbmanager_cross_class_test.go assert through DBManager/Engine, which the seam
// does not have, so they are not carried: not carried, covered by these
// value-level assertions through seam.PalaceCrosslinkMutationService, the same
// surface a tool or the Admin page calls.
//
// Everything here runs against a fresh temporary store (ruling 51's first
// fixture). Nothing reads the live profile.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func crosslinkFixture(t *testing.T) (context.Context, *Store, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	citationCreateDatabase(t, store, "vault")
	citationSaveMemory(t, ctx, store, "m1", "prime", 0, "", "prime root", "body")
	citationSaveMemory(t, ctx, store, "m2", "vault", 0, "", "vault root", "body")
	return ctx, store, dir
}

func crosslinkLink(commandID string, revision uint64, strength float64) seam.PalaceCrosslinkMutation {
	expected, value := revision, strength
	return seam.PalaceCrosslinkMutation{CommandID: commandID, Action: "link", SourceDB: "prime", SourceID: 1,
		TargetDB: "vault", TargetID: 1, RelationType: RelationRelatesTo, Class: int(EdgeClassSemantic),
		Strength: &value, ExpectedRevision: &expected}
}

func crosslinkUnlink(commandID string, revision uint64) seam.PalaceCrosslinkMutation {
	expected := revision
	return seam.PalaceCrosslinkMutation{CommandID: commandID, Action: "unlink", SourceDB: "prime", SourceID: 1,
		TargetDB: "vault", TargetID: 1, RelationType: RelationRelatesTo, Class: int(EdgeClassSemantic),
		ExpectedRevision: &expected}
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
		receipt.Replayed || receipt.AlreadyPresent || receipt.SavedAt == "" {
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

	reopened, err := Open(ctx, dir, "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	reopened.mu.Lock()
	state := reopened.crosslinkStateLocked()
	rows, revision, next := state.count(), state.revision, state.nextID
	var stored CrossDBEdge
	if len(state.edges) == 1 && state.edges[0] != nil {
		stored = *state.edges[0]
	}
	// A context with no stamp records host-api; the receipt key carries it.
	_, replayable := state.receipts[receiptKeyFor(&seam.WriterStamp{Kind: seam.WriterKindHostAPI}, "c1")]
	reopened.mu.Unlock()
	if rows != 1 || revision != 1 || next != 2 || !replayable {
		t.Fatalf("cold reopen lost crosslink state: rows=%d revision=%d next=%d receipt=%v", rows, revision, next, replayable)
	}
	if stored.SourceDB != "prime" || stored.TargetDB != "vault" || stored.RelationType != RelationRelatesTo ||
		stored.Class != EdgeClassSemantic || stored.Strength != 0.75 || stored.CreatedBy != crosslinkCommandPath ||
		stored.ID != 1 {
		t.Fatalf("cold reopen changed the stored row: %+v", stored)
	}
}

// TestCrosslinkReplayConflictAndStaleFence covers the three command-key
// outcomes: an exact replay returns the original receipt, a different payload
// at that key refuses, and a stale fence refuses.
func TestCrosslinkReplayConflictAndStaleFence(t *testing.T) {
	ctx, store, _ := crosslinkFixture(t)
	first, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.5))
	if err != nil {
		t.Fatalf("MutateCrosslink(link): %v", err)
	}

	replay, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.5))
	if err != nil {
		t.Fatalf("MutateCrosslink(replay): %v", err)
	}
	if !replay.Replayed || replay.Added != 1 || replay.CrosslinkRevision != first.CrosslinkRevision ||
		replay.SavedAt != first.SavedAt {
		t.Fatalf("a replay must return the original receipt: %+v", replay)
	}

	if _, err := store.MutateCrosslink(ctx, crosslinkLink("c1", 0, 0.9)); err == nil {
		t.Fatal("a conflicting payload at one command key must refuse")
	} else if code, cause := crosslinkCause(t, err); code != seam.CodeCommitConflict || cause != "command_payload_conflict" {
		t.Fatalf("unexpected conflict refusal: %s / %s", code, cause)
	}

	if _, err := store.MutateCrosslink(ctx, crosslinkUnlink("c2", 0)); err == nil {
		t.Fatal("a stale expected revision must refuse")
	} else if code, cause := crosslinkCause(t, err); code != seam.CodeGenerationStale || cause != "crosslink_revision_mismatch" {
		t.Fatalf("unexpected stale refusal: %s / %s", code, cause)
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
	if !receipt.AlreadyPresent || receipt.Replayed || receipt.Added != 0 || receipt.CrosslinkRevision != 1 ||
		receipt.ExistingID != 1 || receipt.ExistingCreatedAt == "" {
		t.Fatalf("unexpected already-present receipt: %+v", receipt)
	}
	store.mu.Lock()
	rows := store.crosslinkStateLocked().count()
	_, persisted := store.crosslinkStateLocked().receipts[receiptKeyFor(&seam.WriterStamp{Kind: seam.WriterKindHostAPI}, "c2")]
	store.mu.Unlock()
	if rows != 1 {
		t.Fatalf("an already-present link wrote a row: rows=%d", rows)
	}
	if persisted {
		t.Fatal("an already-present link persisted a receipt for a command that applied nothing")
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
	candidate := store.crosslinkStateLocked().clone()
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
	remaining := store.crosslinkStateLocked().clone().edges
	store.mu.Unlock()
	if len(remaining) != 1 || remaining[0].Class != EdgeClassCitation {
		t.Fatalf("unlink removed the wrong class: %+v", remaining)
	}

	if _, err := store.MutateCrosslink(ctx, crosslinkUnlink("c3", 2)); err == nil {
		t.Fatal("a zero-removal unlink must refuse")
	} else if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != "crosslink_row_missing" {
		t.Fatalf("unexpected zero-removal refusal: %s / %s", code, cause)
	}
}

// TestCrosslinkStoredStrengthAboveOneKeepsTheStoredNumber is ruling 22 at the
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
		t.Fatalf("ruling 22's clamp must read confidence 1: %v %v", confidence, clamped)
	}
	store.mu.Lock()
	rows := store.crosslinkStateLocked().clone().edges
	store.mu.Unlock()
	if len(rows) != 1 || rows[0].Strength != 2.5 {
		t.Fatalf("the stored row must keep the number it was written with: %+v", rows)
	}
}
