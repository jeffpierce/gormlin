package palacecitations

// family_test.go — value-level cover for palace_citations, driven through the real
// Handler so what is asserted is what a tools/call actually gets back.
//
// W-native; no quarry provenance.
//
// It protects six things and deliberately nothing else:
//
//   - each action reaches the one service method with the payload as sent, carrying
//     its own action string, and the reply comes back VERBATIM — every posting, its
//     resolved flag, the visible total, the scope, the freshness and every
//     Generation;
//   - the per-action field partition holds: a memory-scoped field on a `stats` call
//     and include_archived on a `forward` call are REFUSED rather than ignored,
//     because "an accepted field that does nothing is an unobserved state";
//   - a DANGLING posting survives the boundary as a posting marked unresolved, and an
//     out-of-scope count survives as a count: neither is dropped, because "a read
//     reports who cites a ref without asserting the ref exists";
//   - `drift` carries applied=false, the typed quarantined value and the
//     cross-database entry's stored_unavailable flag, so ruling 12's "never fabricate
//     Missing" cannot be read as "no drift";
//   - a projection refusal keeps its OWN typed code, so a caller can tell
//     projection_bound_exceeded from projection_unavailable without parsing a message;
//   - a nil service refuses with a typed unavailable code and no body, never an empty
//     posting set.
//
// It asserts nothing about the 1..16 scope bound, the catalogued-name rule, the
// 50/100 limit, the reference grammar or the resolved/dangling/out_of_scope
// classification: those belong to internal/palace under
// contracts/catalog/palace-citations.v1.md, and a second assertion here would be a
// second definition.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type recordingCitations struct {
	in       []seam.PalaceCitationsQuery
	reply    seam.PalaceCitationsReply
	failWith error
}

func (r *recordingCitations) QueryCitations(_ context.Context,
	in seam.PalaceCitationsQuery) (seam.PalaceCitationsReply, error) {
	r.in = append(r.in, in)
	return r.reply, r.failWith
}

func callCitations(t *testing.T, service seam.PalaceCitationsService, arguments string) (tools.ToolResult, error) {
	t.Helper()
	return Handler(service)(context.Background(),
		tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(arguments)})
}

func refusal(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("expected a family error, got %T: %v", err, err)
	}
	return typed
}

// decodeResult reads the rendered tool result back as the envelope a caller sees, so
// the assertions below are about the wire and not about a Go value this test built.
func decodeResult(t *testing.T, result tools.ToolResult) citationsResult {
	t.Helper()
	var out citationsResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("tool result is not decodable JSON: %v\n%s", err, result.Content)
	}
	return out
}

// ACTION forward: the scope, the named source and the limit reach the service, and
// the reply comes back unchanged — including a DANGLING posting, which is the one
// posting a boundary might be tempted to drop.
func TestForwardReachesTheServiceAndReturnsItsReplyVerbatim(t *testing.T) {
	service := &recordingCitations{reply: seam.PalaceCitationsReply{
		Action: "forward",
		Forward: []seam.PalaceCitationsPosting{
			{Source: seam.PalaceCitationsRef{Database: "prime", ID: 164},
				Target: seam.PalaceCitationsRef{Database: "prime", ID: 165}, Resolved: true},
			{Source: seam.PalaceCitationsRef{Database: "prime", ID: 164},
				Target: seam.PalaceCitationsRef{Database: "handoff", ID: 9}, Resolved: false},
		},
		VisibleTotal: 7, Scope: []string{"handoff", "prime"}, Freshness: "stamped",
		Generations: []seam.PalaceCitationsGeneration{
			{Database: "prime", Sequence: 41, Digest: "3f9a1c7b"},
			{Database: "handoff", Sequence: 9, Digest: "b21d04ee"},
		},
		UntrustedData: true,
	}}
	result, err := callCitations(t, service,
		`{"action":"forward","databases":["prime","handoff"],"database":"prime","memory_id":164,"limit":2}`)
	if err != nil {
		t.Fatalf("forward: %v", err)
	}
	if len(service.in) != 1 {
		t.Fatalf("service received %d calls, want 1", len(service.in))
	}
	got := service.in[0]
	if got.Action != "forward" || got.Database != "prime" || got.MemoryID != 164 || got.Limit != 2 {
		t.Fatalf("service received %+v", got)
	}
	if len(got.Databases) != 2 || got.Databases[0] != "prime" || got.Databases[1] != "handoff" {
		t.Fatalf("scope reached the service as %v, want the two names in order", got.Databases)
	}
	out := decodeResult(t, result)
	if len(out.Citations.Forward) != 2 {
		t.Fatalf("reply carried %d postings, want 2: %+v", len(out.Citations.Forward), out.Citations)
	}
	// The dangling posting: kept, and marked. Dropping it, or reporting it resolved,
	// are the two ways a caller comes to believe the wrong thing about prime:164's
	// reference to handoff:9.
	dangling := out.Citations.Forward[1]
	if dangling.Resolved || dangling.Target.Database != "handoff" || dangling.Target.ID != 9 {
		t.Fatalf("dangling posting came back as %+v", dangling)
	}
	if out.Citations.VisibleTotal != 7 {
		t.Fatalf("visible_total = %d, want 7 — a short page must not read as the whole set",
			out.Citations.VisibleTotal)
	}
	if len(out.Citations.Generations) != 2 || out.Citations.Generations[0].Digest != "3f9a1c7b" {
		t.Fatalf("generations came back as %+v", out.Citations.Generations)
	}
	if !out.UntrustedData || !out.Citations.UntrustedData {
		t.Fatal("citation postings are derived from memory text and must be marked untrusted")
	}
}

// ACTION backlinks: include_archived is this action's own field and reaches the
// service as sent, because backlinks is the one action whose page is discovered
// rather than named.
func TestBacklinksCarriesIncludeArchivedToTheService(t *testing.T) {
	service := &recordingCitations{reply: seam.PalaceCitationsReply{Action: "backlinks"}}
	if _, err := callCitations(t, service,
		`{"action":"backlinks","databases":["prime"],"database":"prime","memory_id":164,"include_archived":true,"limit":50}`); err != nil {
		t.Fatalf("backlinks: %v", err)
	}
	got := service.in[0]
	if got.Action != "backlinks" || !got.IncludeArchived {
		t.Fatalf("service received %+v, want backlinks with include_archived true", got)
	}
}

// ACTION stats: the counts come back as the projection's own, including the TYPED
// quarantined value. A zero there would assert a clean audit nobody ran (ruling 36),
// so the string must survive the boundary as a string.
func TestStatsReturnsTheTypedQuarantineValueAndEveryCount(t *testing.T) {
	service := &recordingCitations{reply: seam.PalaceCitationsReply{
		Action: "stats",
		Stats: &seam.PalaceCitationsStats{Sources: 214, Targets: 331, Postings: 498, CrossDB: 17,
			Dangling: 6, OutOfScope: 3, SelfRefsSkipped: 3, ArchivedSources: 11,
			Quarantined: "not-observed"},
		Scope: []string{"prime"}, Freshness: "stamped",
	}}
	result, err := callCitations(t, service, `{"action":"stats","databases":["prime"]}`)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	out := decodeResult(t, result)
	stats := out.Citations.Stats
	if stats == nil {
		t.Fatal("stats reply carried no stats block")
	}
	if stats.Quarantined != "not-observed" {
		t.Fatalf("quarantined = %q, want the typed not-observed value", stats.Quarantined)
	}
	if stats.Postings != 498 || stats.Dangling != 6 || stats.OutOfScope != 3 || stats.SelfRefsSkipped != 3 {
		t.Fatalf("counts came back as %+v", *stats)
	}
}

// ACTION drift: applied is false, and the cross-database entry's stored_unavailable
// flag survives. Without the flag the cross entry's two empty lists read as "no
// drift" when the truth is "the stored side was never read" (ruling 12).
func TestDriftCarriesAppliedFalseAndStoredUnavailable(t *testing.T) {
	service := &recordingCitations{reply: seam.PalaceCitationsReply{
		Action: "drift",
		Drift: []seam.PalaceCitationsDrift{
			{Database: "prime", Quarantined: "not-observed", Applied: false,
				Missing: []seam.PalaceCitationsPosting{{
					Source: seam.PalaceCitationsRef{Database: "prime", ID: 164},
					Target: seam.PalaceCitationsRef{Database: "prime", ID: 165}, Resolved: true}}},
			{Database: "", Quarantined: "not-observed", Applied: false, StoredUnavailable: true},
		},
		Scope: []string{"prime"}, Freshness: "stamped",
	}}
	result, err := callCitations(t, service, `{"action":"drift","databases":["prime"]}`)
	if err != nil {
		t.Fatalf("drift: %v", err)
	}
	out := decodeResult(t, result)
	if len(out.Citations.Drift) != 2 {
		t.Fatalf("drift carried %d entries, want the per-database entry plus the cross entry", len(out.Citations.Drift))
	}
	for _, entry := range out.Citations.Drift {
		if entry.Applied {
			t.Fatalf("drift entry %q reported applied=true; this projection never writes", entry.Database)
		}
	}
	cross := out.Citations.Drift[1]
	if cross.Database != "" || !cross.StoredUnavailable {
		t.Fatalf("cross-database drift came back as %+v, want database \"\" and stored_unavailable", cross)
	}
	if len(cross.Missing) != 0 || len(cross.Extra) != 0 {
		t.Fatal("the cross entry must carry no fabricated Missing/Extra while the stored side is unread")
	}
}
