package palacecitations

// family_refusal_test.go — what palace_citations REFUSES, and what a refusal looks
// like when it arrives. Gormlin-native; nothing ported, and a NAMED SPLIT of
// family_test.go at the refusal boundary for the 300-line file limit (that file
// stood at 338 lines). It carries family_test.go's header by reference and shares its
// helpers — recordingCitations, callCitations, refusal and decodeResult — because both
// files drive the same real Handler.
//
// family_test.go keeps the four actions' successful reads: what reaches the projection
// and what comes back verbatim. This file keeps the other half, which is four distinct
// claims rather than one:
//
//   - the PARTITION: a field belonging to another action is refused, not ignored;
//   - a projection refusal keeps its OWN typed code, so the boundary classifies
//     nothing it did not decide;
//   - a NIL service refuses with no body — "this host cannot read citations" and
//     "nothing cites this memory" are opposite facts;
//   - an EMPTY posting set is a SUCCESS, which is the other half of that same pair and
//     is why it lives here beside the refusals rather than with the reads.

// THE PARTITION. A memory-scoped or page-scoped field on a whole-scope action is
// refused rather than ignored, and so is include_archived on forward — the one field
// whose exclusion is a behavioural claim rather than tidiness (internal/palace's
// forward never reads it, so accepting it would let a caller believe they had
// filtered a page that was never filtered).
import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFieldsBelongingToAnotherActionAreRefused(t *testing.T) {
	service := &recordingCitations{}
	for _, arguments := range []string{
		`{"action":"stats","databases":["prime"],"memory_id":164}`,
		`{"action":"stats","databases":["prime"],"limit":10}`,
		`{"action":"stats","databases":["prime"],"include_archived":true}`,
		`{"action":"stats","databases":["prime"],"cursor":"c1"}`,
		`{"action":"dangling","databases":["prime"],"memory_id":164}`,
		`{"action":"drift","databases":["prime"],"database":"prime"}`,
		`{"action":"forward","databases":["prime"],"database":"prime","memory_id":164,"include_archived":true}`,
	} {
		if _, err := callCitations(t, service, arguments); err == nil {
			t.Errorf("%s was accepted; a field that does nothing is an unobserved state", arguments)
		} else if code := refusal(t, err).Code; code != seam.CodeProtocolUnqualified {
			t.Errorf("%s refused with %s, want %s", arguments, code, seam.CodeProtocolUnqualified)
		}
	}
	if len(service.in) != 0 {
		t.Fatalf("a refused request reached the projection: %+v", service.in)
	}
}

// An unknown action and trailing JSON are refused before the projection is reached.
func TestUnknownActionAndTrailingJSONAreRefused(t *testing.T) {
	service := &recordingCitations{}
	for _, arguments := range []string{
		`{"action":"repair","databases":["prime"]}`,
		`{"databases":["prime"]}`,
		`{"action":"stats","databases":["prime"]}{"action":"stats","databases":["other"]}`,
		`not json`,
	} {
		if _, err := callCitations(t, service, arguments); err == nil {
			t.Errorf("%s was accepted", arguments)
		}
	}
	if len(service.in) != 0 {
		t.Fatalf("a refused request reached the projection: %+v", service.in)
	}
}

// A PROJECTION REFUSAL KEEPS ITS OWN TYPED CODE. The contract's three codes must
// arrive as themselves, so a caller can tell an exceeded entry bound from a snapshot
// that would not load without reading a message.
func TestProjectionRefusalKeepsItsTypedCode(t *testing.T) {
	for _, want := range []seam.Code{seam.CodeRouteUnavailable, seam.CodeProtocolUnqualified, seam.CodeGenerationStale, seam.CodeCitationSizeLimit} {
		service := &recordingCitations{failWith: seam.TypedError{Code: want,
			Message:         "The Palace citation projection is unavailable.",
			UnderlyingCause: seam.UnderlyingCause{Source: "palace.citations", Type: "projection_bound_exceeded"},
			CauseType:       seam.RefusalDependencyUnavailable}}
		_, err := callCitations(t, service, `{"action":"stats","databases":["prime"]}`)
		if code := refusal(t, err).Code; code != want {
			t.Errorf("projection refusal arrived as %s, want %s", code, want)
		}
	}
}

// A NIL SERVICE REFUSES AND ANSWERS NOTHING. "This projection never concludes 'no
// citations' from a snapshot that failed to load, and an empty success is distinct
// from unavailable" — an unwired host is the same mistake one level further out.
func TestNilServiceRefusesEveryActionWithNoBody(t *testing.T) {
	for _, arguments := range []string{
		`{"action":"forward","databases":["prime"],"database":"prime","memory_id":1}`,
		`{"action":"backlinks","databases":["prime"],"database":"prime","memory_id":1}`,
		`{"action":"stats","databases":["prime"]}`,
		`{"action":"drift","databases":["prime"]}`,
		`{"action":"dangling","databases":["prime"]}`,
	} {
		result, err := callCitations(t, nil, arguments)
		if code := refusal(t, err).Code; code != seam.CodeRouteUnavailable {
			t.Errorf("%s refused with %s, want %s", arguments, code, seam.CodeRouteUnavailable)
		}
		if result.Content != "" {
			t.Errorf("%s returned a body on an unwired host: %q", arguments, result.Content)
		}
	}
}

// An EMPTY posting set is a SUCCESS. A memory that genuinely cites nothing and a
// projection that could not be reached must not render the same way, and this is the
// half of that pair that must not be an error.
func TestEmptyPostingSetIsASuccessfulRead(t *testing.T) {
	service := &recordingCitations{reply: seam.PalaceCitationsReply{
		Action: "forward", VisibleTotal: 0, Scope: []string{"prime"}, Freshness: "stamped",
		Generations: []seam.PalaceCitationsGeneration{{Database: "prime", Sequence: 41, Digest: "3f9a1c7b"}},
	}}
	result, err := callCitations(t, service,
		`{"action":"forward","databases":["prime"],"database":"prime","memory_id":164}`)
	if err != nil {
		t.Fatalf("an empty posting set must be a successful read, got %v", err)
	}
	out := decodeResult(t, result)
	if len(out.Citations.Forward) != 0 || out.Citations.VisibleTotal != 0 {
		t.Fatalf("expected an empty page, got %+v", out.Citations)
	}
	if len(out.Citations.Generations) != 1 {
		t.Fatal("an empty success still names the Generation it was computed from")
	}
}

// The advertised definition must carry a parseable schema and a description, because
// tools_list.go DROPS a family whose InputSchema is not valid JSON — a mounted family
// nobody can see.
func TestDefinitionAdvertisesAParseableSchema(t *testing.T) {
	definition := Definition()
	if definition.Name != FamilyName {
		t.Fatalf("definition name = %q, want %q", definition.Name, FamilyName)
	}
	var shape map[string]any
	if err := json.Unmarshal(definition.InputSchema, &shape); err != nil {
		t.Fatalf("input schema is not valid JSON: %v", err)
	}
	if definition.Description == "" {
		t.Fatal("definition advertises no description")
	}
}
