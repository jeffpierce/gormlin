package palace

// crosslink_query_test.go — targeted regression cover for the crosslink read
// surface's wire contract and for the two expensive failures it exists to
// prevent: an endpoint the caller never asked about being reported as MISSING
// (which reads as "that memory is gone" and invites an unlink), and a follow
// answering from a set-scoped projection that a crosslink write has already
// invalidated without moving any Generation digest.
//
// W-native; no quarry provenance. The quarry's ListCrossDBEdges has no page
// order, no endpoint resolution, no Generation set and no revision, and its tests
// assert through DBManager, which the seam does not have: not carried, covered by
// the value-level assertions here through seam.PalaceCrosslinkQueryService, the
// same surface the palace_crosslink tool calls.
//
// Everything here runs against a fresh temporary store (ruling 51's first
// fixture). Nothing reads the live profile.

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crosslinkReadFixture builds prime/vault/attic with one memory each, links
// prime:1 to vault:1 and prime:1 to attic:1, then deletes attic's memory so one
// crosslink is genuinely dangling.
func crosslinkReadFixture(t *testing.T) (context.Context, *Store, seam.PalaceCrosslinkQueryService) {
	t.Helper()
	ctx, store, _ := crosslinkFixture(t)
	citationCreateDatabase(t, store, "attic")
	attic := citationSaveMemory(t, ctx, store, "m3", "attic", 0, "", "attic root", "body")

	expected := uint64(0)
	strength := 0.5
	if _, err := store.MutateCrosslink(ctx, seam.PalaceCrosslinkMutation{CommandID: "x1", Action: "link",
		SourceDB: "prime", SourceID: 1, TargetDB: "vault", TargetID: 1, RelationType: RelationRelatesTo,
		Class: int(EdgeClassSemantic), Strength: &strength, ExpectedRevision: &expected}); err != nil {
		t.Fatalf("link prime->vault: %v", err)
	}
	expected, strength = 1, 1.5 // above 1 on purpose: ruling 22's clamp
	if _, err := store.MutateCrosslink(ctx, seam.PalaceCrosslinkMutation{CommandID: "x2", Action: "link",
		SourceDB: "prime", SourceID: 1, TargetDB: "attic", TargetID: 1, RelationType: RelationSupersedes,
		Class: int(EdgeClassSemantic), Strength: &strength, ExpectedRevision: &expected}); err != nil {
		t.Fatalf("link prime->attic: %v", err)
	}
	// The crosslink to attic:1 is deliberately left in place across this delete:
	// "Deleting a memory removes its incident same-database edges only", so the
	// cross row survives and becomes dangling.
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "d1", Database: "attic",
		Action: "delete", ExpectedUpdatedAt: attic.Memory.UpdatedAt,
		Memory: seam.PalaceMemory{ID: attic.Memory.ID}}); err != nil {
		t.Fatalf("delete attic:1: %v", err)
	}
	return ctx, store, NewCrosslinkService(store, store, slog.Default())
}

// TestCrosslinkQueryPagesInOrderAndResolvesNothing holds the query action's
// scope: rows in the contract's total order, an exact total, and both endpoints
// reported unresolved with their canonical `<database>/memory/<id>` identity
// (ruling 54) rather than a summary it never read.
func TestCrosslinkQueryPagesInOrderAndResolvesNothing(t *testing.T) {
	ctx, _, service := crosslinkReadFixture(t)

	page, err := service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1})
	if err != nil {
		t.Fatalf("QueryCrosslinks: %v", err)
	}
	if page.Total != 2 || len(page.Rows) != 2 {
		t.Fatalf("total=%d rows=%d, want 2 and 2", page.Total, len(page.Rows))
	}
	if page.Limit != crosslinkDefaultLimit {
		t.Fatalf("default limit = %d, want %d", page.Limit, crosslinkDefaultLimit)
	}
	if page.CrosslinkRevision != 2 {
		t.Fatalf("crosslink revision = %d, want 2", page.CrosslinkRevision)
	}
	if !page.UntrustedData {
		t.Fatal("a crosslink page must be marked untrusted_data")
	}
	// Order: source database, source id, target database, target id, relation.
	// prime->attic sorts before prime->vault on target database.
	if page.Rows[0].Target.Database != "attic" || page.Rows[1].Target.Database != "vault" {
		t.Fatalf("page order = %q then %q, want attic then vault",
			page.Rows[0].Target.Database, page.Rows[1].Target.Database)
	}
	for _, row := range page.Rows {
		if row.Source.Resolved || row.Target.Resolved {
			t.Fatalf("query resolved an endpoint it never read: %+v", row)
		}
		if row.Source.Missing || row.Target.Missing || row.Source.OutOfScope || row.Target.OutOfScope {
			t.Fatalf("query asserted an absence it never observed: %+v", row)
		}
		if row.Source.Node != "prime/memory/1" {
			t.Fatalf("source node identity = %q, want prime/memory/1", row.Source.Node)
		}
	}
	// Ruling 22: the attic row was written with strength 1.5, so it reads as
	// confidence 1 with the exact stored number preserved beside it.
	attic := page.Rows[0]
	if attic.Strength != 1.5 || attic.Confidence != 1 {
		t.Fatalf("strength/confidence = %v/%v, want 1.5/1", attic.Strength, attic.Confidence)
	}
	if attic.StoredStrength == nil || *attic.StoredStrength != 1.5 {
		t.Fatalf("stored_strength = %v, want 1.5 on a clamped row", attic.StoredStrength)
	}
	if page.Rows[1].StoredStrength != nil {
		t.Fatalf("stored_strength = %v, want absent on an unclamped row", page.Rows[1].StoredStrength)
	}
	if attic.ClassName != "semantic" || attic.Class != int(EdgeClassSemantic) {
		t.Fatalf("class = %d/%q, want semantic", attic.Class, attic.ClassName)
	}

	// Paging keeps the exact total and never reports a short page as complete.
	second, err := service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1,
		Offset: 1, Limit: 1})
	if err != nil {
		t.Fatalf("QueryCrosslinks(page 2): %v", err)
	}
	if second.Total != 2 || len(second.Rows) != 1 || second.Rows[0].Target.Database != "vault" {
		t.Fatalf("second page = %+v, want total 2 with the vault row", second)
	}
	past, err := service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1, Offset: 99})
	if err != nil {
		t.Fatalf("QueryCrosslinks(offset past end): %v", err)
	}
	if past.Total != 2 || len(past.Rows) != 0 {
		t.Fatalf("offset past the end = %+v, want total 2 and no rows", past)
	}
}

// TestCrosslinkQueryRefusals covers the ERR-PROTOCOL-UNQUALIFIED and
// ERR-ROUTE-UNAVAILABLE vocabulary: an uncatalogued database is never an empty
// page, and a limit past the bound refuses instead of being clamped.
func TestCrosslinkQueryRefusals(t *testing.T) {
	ctx, _, service := crosslinkReadFixture(t)

	_, err := service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "nope", MemoryID: 1})
	if err == nil {
		t.Fatal("an uncatalogued database must refuse, never answer an empty page")
	}
	if code, cause := crosslinkCause(t, err); code != seam.CodeRouteUnavailable || cause != CauseProjectionUnavailable {
		t.Fatalf("uncatalogued database = %s/%s, want %s/%s", code, cause,
			seam.CodeRouteUnavailable, CauseProjectionUnavailable)
	}

	_, err = service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 0})
	if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != "crosslink_query_invalid" {
		t.Fatalf("memory_id 0 = %s/%s, want %s/crosslink_query_invalid", code, cause, seam.CodeProtocolUnqualified)
	}

	_, err = service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1, Limit: 101})
	if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != "crosslink_limit_bound" {
		t.Fatalf("limit 101 = %s/%s, want %s/crosslink_limit_bound", code, cause, seam.CodeProtocolUnqualified)
	}

	_, err = service.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1, Offset: -1})
	if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != "crosslink_page_invalid" {
		t.Fatalf("offset -1 = %s/%s, want %s/crosslink_page_invalid", code, cause, seam.CodeProtocolUnqualified)
	}
}
