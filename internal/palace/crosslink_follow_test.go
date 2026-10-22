package palace

// crosslink_follow_test.go — the follow action's half of the crosslink read
// cover. Split from crosslink_query_test.go at a function boundary for CLAUDE.md's
// 300-line bound; that file's header governs both halves and holds the shared
// fixture.

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestCrosslinkFollowSeparatesOutOfScopeFromMissing is the expensive failure this
// surface exists to avoid. attic:1 was deleted, so an endpoint in an attic-scoped
// follow is MISSING; the same endpoint in a follow that does not name attic is
// OUT OF SCOPE, and the two must never read as one.
func TestCrosslinkFollowSeparatesOutOfScopeFromMissing(t *testing.T) {
	ctx, _, service := crosslinkReadFixture(t)

	narrow, err := service.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
		Databases: []string{"prime", "vault"}})
	if err != nil {
		t.Fatalf("FollowCrosslinks(prime,vault): %v", err)
	}
	if narrow.Total != 2 || len(narrow.Rows) != 2 {
		t.Fatalf("narrow follow total=%d rows=%d, want 2 and 2", narrow.Total, len(narrow.Rows))
	}
	if narrow.Freshness != string(FreshnessStamped) {
		t.Fatalf("freshness = %q, want %q", narrow.Freshness, FreshnessStamped)
	}
	if len(narrow.Generations) != 2 {
		t.Fatalf("follow carried %d generations, want 2 (one per named database)", len(narrow.Generations))
	}
	if narrow.CrosslinkRevision != 2 {
		t.Fatalf("follow crosslink revision = %d, want 2", narrow.CrosslinkRevision)
	}
	atticEndpoint := narrow.Rows[0].Target
	if atticEndpoint.Database != "attic" {
		t.Fatalf("first row target = %q, want attic", atticEndpoint.Database)
	}
	if !atticEndpoint.OutOfScope || atticEndpoint.Missing || atticEndpoint.Resolved {
		t.Fatalf("an unnamed database's endpoint = %+v, want out_of_scope only", atticEndpoint)
	}
	vaultEndpoint := narrow.Rows[1].Target
	if !vaultEndpoint.Resolved || vaultEndpoint.Missing || vaultEndpoint.Subject != "vault root" {
		t.Fatalf("a named database's present endpoint = %+v, want resolved with its subject", vaultEndpoint)
	}
	if narrow.Rows[1].Source.Subject != "prime root" {
		t.Fatalf("source endpoint = %+v, want the prime summary", narrow.Rows[1].Source)
	}

	wide, err := service.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
		Databases: []string{"prime", "vault", "attic"}})
	if err != nil {
		t.Fatalf("FollowCrosslinks(prime,vault,attic): %v", err)
	}
	dangling := wide.Rows[0].Target
	if dangling.Database != "attic" {
		t.Fatalf("first row target = %q, want attic", dangling.Database)
	}
	if !dangling.Resolved || !dangling.Missing || dangling.OutOfScope {
		t.Fatalf("a deleted endpoint in scope = %+v, want resolved and missing", dangling)
	}
	if dangling.Subject != "" || dangling.UpdatedAt != "" {
		t.Fatalf("a missing endpoint invented content: %+v", dangling)
	}
	if len(wide.Generations) != 3 {
		t.Fatalf("wide follow carried %d generations, want 3", len(wide.Generations))
	}
}

// TestCrosslinkFollowScopeRefusals covers the explicit-scope rules: no scope, a
// scope past the ViewSet bound, a duplicate name, and a scope that does not name
// the database being followed — which would otherwise let follow read a database
// the caller never asked for, the exact injection r52 forbids.
func TestCrosslinkFollowScopeRefusals(t *testing.T) {
	ctx, _, service := crosslinkReadFixture(t)

	cases := []struct {
		name  string
		in    seam.PalaceCrosslinkFollow
		cause string
	}{
		{"no scope", seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1}, "crosslink_scope_empty"},
		{"duplicate", seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
			Databases: []string{"prime", "prime"}}, "crosslink_scope_duplicate"},
		{"missing self", seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
			Databases: []string{"vault"}}, "crosslink_scope_missing_database"},
		{"invalid name", seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
			Databases: []string{"prime", "bad/name"}}, "crosslink_scope_invalid"},
	}
	for _, testCase := range cases {
		_, err := service.FollowCrosslinks(ctx, testCase.in)
		if err == nil {
			t.Fatalf("%s: expected a refusal", testCase.name)
		}
		if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != testCase.cause {
			t.Fatalf("%s = %s/%s, want %s/%s", testCase.name, code, cause, seam.CodeProtocolUnqualified, testCase.cause)
		}
	}

	over := make([]string, 0, ProjectionMaxViewSetDatabases+1)
	for i := 0; i <= ProjectionMaxViewSetDatabases; i++ {
		over = append(over, "db"+string(rune('a'+i)))
	}
	_, err := service.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1, Databases: over})
	if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != "crosslink_scope_bound_exceeded" {
		t.Fatalf("17 databases = %s/%s, want %s/crosslink_scope_bound_exceeded", code, cause, seam.CodeProtocolUnqualified)
	}

	// An absent database named in the scope refuses the whole call: AcquireViews is
	// all-or-nothing (ruling 7), so nothing can answer from a partial set.
	_, err = service.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
		Databases: []string{"prime", "ghost"}})
	if err == nil {
		t.Fatal("an absent named database must refuse the follow, not answer a partial set")
	}
	if code, _ := crosslinkCause(t, err); code != seam.CodeRouteUnavailable {
		t.Fatalf("absent named database = %s, want %s", code, seam.CodeRouteUnavailable)
	}
}

// TestCrosslinkSetProjectionStampsEveryGenerationAndRevision is ruling 3 in one
// assertion pair: StampSet reports the whole built set, Footprint.BuiltSet names
// it, and a crosslink write invalidates the build even though it moves no
// Generation digest.
func TestCrosslinkSetProjectionStampsEveryGenerationAndRevision(t *testing.T) {
	ctx, store, service := crosslinkReadFixture(t)
	scope := []string{"attic", "prime", "vault"}

	if _, err := service.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
		Databases: scope}); err != nil {
		t.Fatalf("FollowCrosslinks: %v", err)
	}
	projection := service.(*crosslinkService).projection
	generations, state := projection.StampSet()
	if state != ProjectionReady {
		t.Fatalf("state = %q, want %q", state, ProjectionReady)
	}
	if len(generations) != 3 {
		t.Fatalf("StampSet reported %d generations, want 3", len(generations))
	}
	footprint := projection.Footprint()
	if footprint.ProjectionName != crosslinkProjectionName {
		t.Fatalf("footprint name = %q, want %q", footprint.ProjectionName, crosslinkProjectionName)
	}
	if len(footprint.BuiltSet) != 3 {
		t.Fatalf("footprint BuiltSet has %d generations, want 3", len(footprint.BuiltSet))
	}
	if footprint.Entries == 0 {
		t.Fatal("footprint reported no entries for a build with rows and endpoints")
	}

	digestsBefore := make(map[string]string, len(generations))
	for _, generation := range generations {
		digestsBefore[generation.Database] = generation.Digest
	}

	// A crosslink write advances the crosslink revision and deliberately moves no
	// per-database Generation digest. Freshness must still fail.
	expected := uint64(2)
	if _, err := store.MutateCrosslink(ctx, seam.PalaceCrosslinkMutation{CommandID: "x3", Action: "unlink",
		SourceDB: "prime", SourceID: 1, TargetDB: "vault", TargetID: 1, RelationType: RelationRelatesTo,
		Class: int(EdgeClassSemantic), ExpectedRevision: &expected}); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	fresh, err := projection.fresh(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	if fresh {
		t.Fatal("the projection reported fresh after a crosslink write; the revision is the second freshness input")
	}

	after, err := service.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
		Databases: scope})
	if err != nil {
		t.Fatalf("FollowCrosslinks after unlink: %v", err)
	}
	if after.Total != 1 || after.CrosslinkRevision != 3 {
		t.Fatalf("rebuilt follow = total %d at revision %d, want 1 at 3", after.Total, after.CrosslinkRevision)
	}
	for _, generation := range after.Generations {
		if digestsBefore[generation.Database] != generation.Digest {
			t.Fatalf("a crosslink write moved %s's Generation digest", generation.Database)
		}
	}

	projection.Discard()
	if _, state := projection.StampSet(); state != ProjectionEmpty {
		t.Fatalf("state after Discard = %q, want %q", state, ProjectionEmpty)
	}
}
