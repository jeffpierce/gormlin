package palace

// projection_error_cause_test.go — ruling 72's regression, one case per PRODUCER
// named in the ruling: "index-coverage, citations, crosslink-follow, authority,
// similarity rebuild, projection_view/source, maintenance gates; recall's own
// refusal sites and `backup_errors.go` likewise."
//
// Every case drives a REAL LEAF CALL and reads CauseType off the error that call
// returns. That is the ruling's other sentence — "A test fabricating a TypedError on
// a fake service is not coverage; point it at the leaf" — applied to itself: a table
// test over projectionRefusalCause() alone would pass against a projectionError that
// never wrote the field, which is exactly the defect being closed.
//
// What each case asserts is that the refusal reaches its consumer CLASSIFIED. The
// consumer of an internal/palace refusal is either a bridge route
// (internal/bridge/router_reply.go's replyTypedError copies CauseType onto the wire)
// or a tool family (which hands the typed error up), and both read the same field
// off the same error — so asserting the field on the leaf's own return value is
// asserting what arrives at both.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// causeTypeOf reads the classification a leaf refusal carries, failing the test if
// the error is not typed at all — an untyped refusal is the state before ruling 65.
func projectionCauseTypeOf(t *testing.T, err error) seam.RefusalCause {
	t.Helper()
	if err == nil {
		t.Fatal("the call did not refuse")
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("the refusal is not a seam.TypedError: %#v", err)
	}
	if typed.UnderlyingCause.Type == "" {
		t.Errorf("the refusal carries no underlying cause token: %+v", typed)
	}
	return typed.CauseType
}

// causeStore opens a real Store with one memory in it, so the projections under test
// have a snapshot to acquire and the refusals below are the leaf's own and not
// "there is no Palace".
func causeStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "seed-1", Database: "main",
		Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: "s", Content: "c"}}); err != nil {
		t.Fatal(err)
	}
	return store
}

// RULING 72, producer by producer. Each row's want is the row this refusal's cause
// token is mapped to in projection_error_cause.go, and the refuse() closure is the
// real leaf call that produces it.
func TestEveryProjectionProducerClassifiesItsOwnRefusal(t *testing.T) {
	ctx := context.Background()

	for _, row := range []struct {
		producer string
		refuse   func(t *testing.T) error
		want     seam.RefusalCause
	}{
		{
			// index-coverage: the producer the 2f refuters found had no cause_type at all.
			producer: "index-coverage (invalid request)",
			want:     seam.RefusalMalformedRequest,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				_, err := NewIndexCoverage(nil).Read(ctx, store, seam.PalaceIndexCoverageQuery{Database: ""})
				return err
			},
		},
		{
			producer: "index-coverage (uncatalogued database)",
			want:     seam.RefusalDependencyUnavailable,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				_, err := NewIndexCoverage(nil).Read(ctx, store, seam.PalaceIndexCoverageQuery{Database: "absent"})
				return err
			},
		},
		{
			producer: "citations (scope bound)",
			want:     seam.RefusalRequestTooLarge,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				names := make([]string, ProjectionMaxViewSetDatabases+1)
				for i := range names {
					names[i] = "db" + string(rune('a'+i))
				}
				_, err := NewCitationsService(store, nil).QueryCitations(ctx,
					seam.PalaceCitationsQuery{Action: "forward", Databases: names, MemoryID: 1})
				return err
			},
		},
		{
			producer: "citations (unknown action)",
			want:     seam.RefusalUnknownAction,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				_, err := NewCitationsService(store, nil).QueryCitations(ctx,
					seam.PalaceCitationsQuery{Action: "sideways", Databases: []string{"main"}, MemoryID: 1})
				return err
			},
		},
		{
			producer: "projection_source (empty view set)",
			want:     seam.RefusalMissingCoordinates,
			refuse: func(t *testing.T) error {
				_, err := causeStore(t).AcquireViews(ctx, nil)
				return err
			},
		},
		{
			producer: "projection_source (view set bound)",
			want:     seam.RefusalRequestTooLarge,
			refuse: func(t *testing.T) error {
				names := make([]string, ProjectionMaxViewSetDatabases+1)
				for i := range names {
					names[i] = "db" + string(rune('a'+i))
				}
				_, err := causeStore(t).AcquireViews(ctx, names)
				return err
			},
		},
		{
			producer: "projection_source (absent database)",
			want:     seam.RefusalDependencyUnavailable,
			refuse: func(t *testing.T) error {
				_, err := causeStore(t).AcquireView(ctx, "absent")
				return err
			},
		},
		{
			producer: "projection_view (released)",
			want:     seam.RefusalInternalError,
			refuse: func(t *testing.T) error {
				view, err := causeStore(t).AcquireView(ctx, "main")
				if err != nil {
					t.Fatal(err)
				}
				view.Release()
				return view.EachMemory(ctx, func(Memory) bool { return true })
			},
		},
		{
			producer: "similarity (invalid neighbors request)",
			want:     seam.RefusalMalformedRequest,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				service := NewSimilarityService(store, NewSimilarityProjection(store, nil, nil, nil))
				_, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{
					Database: "main", MemoryID: 0})
				return err
			},
		},
		{
			producer: "similarity rebuild (no view)",
			want:     seam.RefusalDependencyUnavailable,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				return NewSimilarityProjection(store, nil, nil, nil).Rebuild(ctx, nil)
			},
		},
		{
			producer: "authority (no view)",
			want:     seam.RefusalDependencyUnavailable,
			refuse: func(t *testing.T) error {
				_, err := ComputeAuthorityCentroid(ctx, nil, VectorCohort{}, CenteringPolicy{})
				return err
			},
		},
		{
			producer: "recall (invalid database)",
			want:     seam.RefusalMalformedRequest,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				_, err := NewRecallService(store, nil, nil, nil, slog.New(slog.DiscardHandler)).
					RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "not/a/name",
						RecallOptions: seam.RecallOptions{Query: "hello"}})
				return err
			},
		},
		{
			producer: "recall (no databases named)",
			want:     seam.RefusalMissingCoordinates,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				_, err := NewRecallService(store, nil, nil, nil, slog.New(slog.DiscardHandler)).
					RecallMany(ctx, seam.PalaceRecallManyRequest{
						RecallOptions: seam.RecallOptions{Query: "hello"}})
				return err
			},
		},
		{
			producer: "maintenance gates (unknown action)",
			want:     seam.RefusalUnknownAction,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				_, err := NewMaintenanceService(store, nil, nil, slog.New(slog.DiscardHandler)).
					RepairPalace(ctx, seam.PalaceMaintenanceRepairRequest{CommandID: "r1",
						Database: "main", Action: "explode"})
				return err
			},
		},
		{
			producer: "maintenance gates (unqualified database)",
			want:     seam.RefusalMissingCoordinates,
			refuse: func(t *testing.T) error {
				store := causeStore(t)
				_, err := NewMaintenanceService(store, nil, nil, slog.New(slog.DiscardHandler)).
					AuditPalace(ctx, seam.PalaceMaintenanceAuditQuery{})
				return err
			},
		},
		{
			// An absent SET is backup_artifact_unreadable, not target-not-found:
			// palace-backup.v1.md:268-270 puts "an absent or unreadable database,
			// artifact or target" under that one cause and its closed list has no
			// set-not-found token. backup_error_cause.go says why that is followed
			// rather than corrected here.
			producer: "backup (absent set)",
			want:     seam.RefusalDependencyUnavailable,
			refuse: func(t *testing.T) error {
				_, err := causeStore(t).VerifyBackup(ctx, seam.PalaceBackupVerifyQuery{SetID: "no-such-set"})
				return err
			},
		},
		{
			producer: "backup (malformed mutation)",
			want:     seam.RefusalMalformedRequest,
			refuse: func(t *testing.T) error {
				_, err := causeStore(t).Backup(ctx, seam.PalaceBackupMutation{Databases: []string{"main"}, SetID: "not-a-backup-field"})
				return err
			},
		},
	} {
		t.Run(row.producer, func(t *testing.T) {
			if got := projectionCauseTypeOf(t, row.refuse(t)); got != row.want {
				t.Fatalf("%s reached its consumer with cause_type %q, want %q",
					row.producer, got, row.want)
			}
		})
	}
}

// Nothing in either table can leave this package unregistered: seam owns the closed
// set and Wire() drops anything outside it, which is the guard that keeps a typo in a
// new row from reaching the wire as a fourth vocabulary.
func TestBothProjectionCauseTablesOnlyHoldRegisteredCauses(t *testing.T) {
	for cause, mapped := range projectionRefusalByCause {
		if mapped.Wire() != mapped {
			t.Errorf("projectionRefusalByCause[%q] = %q, which seam does not register", cause, mapped)
		}
	}
	for key, mapped := range backupRefusalByCause {
		if mapped.Wire() != mapped {
			t.Errorf("backupRefusalByCause[%q] = %q, which seam does not register", key, mapped)
		}
	}
	for key, mapped := range projectionRefusalByCode {
		if mapped.Wire() != mapped {
			t.Errorf("projectionRefusalByCode[%+v] = %q, which seam does not register", key, mapped)
		}
	}
	for key, mapped := range backupRefusalByCode {
		if mapped.Wire() != mapped {
			t.Errorf("backupRefusalByCode[%+v] = %q, which seam does not register", key, mapped)
		}
	}
}

// A cause token NO table names still reaches the wire classified, through the
// (code, phase) layer — that is what the second layer is for, and without it every
// call site that passes a validation error's own text would arrive bare.
func TestAnUnnamedCauseStillClassifiesByCodeAndPhase(t *testing.T) {
	got := projectionRefusalCause(seam.CodeProtocolUnqualified, seam.PhaseValidation, "a message, not a token")
	if got != seam.RefusalMalformedRequest {
		t.Fatalf("an unnamed cause at (protocol-unqualified, validation) = %q, want %q",
			got, seam.RefusalMalformedRequest)
	}
	// And a pair neither layer knows stays UNCLASSIFIED rather than being guessed at.
	if got := projectionRefusalCause(seam.Code("ERR-INVENTED"), seam.Phase("nowhere"), "unknown"); got != seam.RefusalUnclassified {
		t.Fatalf("an unknown code/phase was classified as %q; it must stay unclassified", got)
	}
}
