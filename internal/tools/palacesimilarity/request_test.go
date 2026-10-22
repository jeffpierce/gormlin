package palacesimilarity

// request_test.go — W-native; no quarry provenance. A NAMED SPLIT of family_test.go at
// the refusal boundary, for CLAUDE.md's 300-line bound, matching the production split
// (request.go). Same header as family_test.go; the recording service, the call helper
// and the refusal helper are shared from it.
//
// It carries the refusal half: the per-action field partition, the projection's own
// typed code surviving, the nil-service unavailable refusal, and the advertised
// definition a face lists.

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The partition: each action refuses the other's fields rather than ignoring them.
func TestActionsRefuseEachOthersFields(t *testing.T) {
	service := &recordingSimilarity{}
	for name, arguments := range map[string]string{
		"memory_id on stats":       `{"action":"stats","database":"prime","memory_id":7}`,
		"min_score on stats":       `{"action":"stats","database":"prime","min_score":0.5}`,
		"reciprocal_only on stats": `{"action":"stats","database":"prime","reciprocal_only":true}`,
		"unknown field":            `{"action":"neighbors","database":"prime","memory_id":7,"nope":1}`,
		"trailing JSON":            `{"action":"neighbors","database":"prime","memory_id":7} {}`,
		"unknown action":           `{"action":"rebuild","database":"prime"}`,
		"absent action":            `{"database":"prime","memory_id":7}`,
	} {
		_, err := callSimilarity(t, service, arguments)
		typed := refusal(t, err)
		if typed.Code != seam.CodeProtocolUnqualified {
			t.Errorf("%s: code = %s, want %s", name, typed.Code, seam.CodeProtocolUnqualified)
		}
	}
	if len(service.neighborsIn) != 0 || len(service.statsIn) != 0 {
		t.Fatalf("a refused request still reached the service: neighbors=%d stats=%d",
			len(service.neighborsIn), len(service.statsIn))
	}
}

// A projection refusal keeps its own code and cause. Three of the contract's states
// are checked because they are the three a caller must be able to tell apart: a bad
// request, a cohort past its cap, and a database that would not load.
func TestServiceRefusalKeepsItsOwnTypedCode(t *testing.T) {
	for name, want := range map[string]seam.Code{
		"invalid request":  seam.CodeProtocolUnqualified,
		"bound exceeded":   seam.CodeRouteUnavailable,
		"stale generation": seam.CodeGenerationStale,
	} {
		service := &recordingSimilarity{failWith: seam.TypedError{Code: want, Message: name,
			UnderlyingCause: seam.UnderlyingCause{Source: "palace.similarity", Type: name}}}
		_, err := callSimilarity(t, service, `{"action":"neighbors","database":"prime","memory_id":7}`)
		typed := refusal(t, err)
		if typed.Code != want {
			t.Errorf("%s: code = %s, want %s (the projection's own)", name, typed.Code, want)
		}
		if typed.Message != name {
			t.Errorf("%s: message = %q, want the projection's own", name, typed.Message)
		}
	}
}

// A nil service refuses with a typed unavailable code and returns no body: "this host
// cannot read similarity" and "nothing is similar" are opposite facts.
func TestNilServiceRefusesBothActions(t *testing.T) {
	for _, arguments := range []string{
		`{"action":"neighbors","database":"prime","memory_id":7}`,
		`{"action":"stats","database":"prime"}`,
	} {
		result, err := callSimilarity(t, nil, arguments)
		typed := refusal(t, err)
		if typed.Code != seam.CodeRouteUnavailable {
			t.Errorf("%s: code = %s, want %s", arguments, typed.Code, seam.CodeRouteUnavailable)
		}
		if result.Content != "" {
			t.Errorf("%s: an unavailable family returned a body: %q", arguments, result.Content)
		}
	}
}

// The advertised definition is what a face lists, so its name and schema are part of
// the wire contract: a family whose InputSchema will not parse is dropped from
// tools/list by the server and becomes invisible while appearing mounted.
func TestDefinitionAdvertisesBothActionsWithAParsableSchema(t *testing.T) {
	definition := Definition()
	// The literal is deliberate: FamilyName is what the mounter keys on, and the exact
	// string is what a face's `families` configuration entry and tools/list must match.
	if definition.Name != FamilyName {
		t.Fatalf("definition name = %q, want FamilyName %q", definition.Name, FamilyName)
	}
	if FamilyName != "palace_similarity" {
		t.Fatalf("FamilyName = %q, want palace_similarity", FamilyName)
	}
	var schema struct {
		AdditionalProperties bool     `json:"additionalProperties"`
		Required             []string `json:"required"`
		Properties           struct {
			Action struct {
				Enum []string `json:"enum"`
			} `json:"action"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
		t.Fatalf("the advertised schema is not valid JSON: %v", err)
	}
	if schema.AdditionalProperties {
		t.Error("the advertised schema allows additional properties; the decoder refuses them")
	}
	if len(schema.Properties.Action.Enum) != 2 {
		t.Fatalf("advertised actions = %v, want exactly neighbors and stats", schema.Properties.Action.Enum)
	}
}
