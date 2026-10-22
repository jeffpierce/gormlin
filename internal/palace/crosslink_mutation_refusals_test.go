package palace

// crosslink_mutation_refusals_test.go — the protocol refusal table for
// gormlin.palace.crosslink.mutate.v1. Split from crosslink_mutation_test.go at a
// function boundary for the 300-line bound; that file's header governs both, and
// its fixture helpers are shared.

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestCrosslinkRequestRefusals covers the protocol refusals the contract names
// by cause, including the registry as write admission for this surface.
func TestCrosslinkRequestRefusals(t *testing.T) {
	ctx, store, _ := crosslinkFixture(t)
	cases := []struct {
		name    string
		mutate  func(seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation
		wantErr string
	}{
		{name: "same database", wantErr: "same_database_crosslink", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.TargetDB = in.SourceDB
			return in
		}},
		{name: "wildcard relation", wantErr: "wildcard_relation", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.RelationType = ""
			return in
		}},
		{name: "unregistered relation", wantErr: "relation_unregistered", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.RelationType = "invented_by_a_caller"
			return in
		}},
		{name: "gated relation", wantErr: "relation_gated", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.RelationType = RelationDerivedFrom
			return in
		}},
		{name: "citation class", wantErr: "class_not_semantic", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.Class = int(EdgeClassCitation)
			return in
		}},
		{name: "unknown class", wantErr: "unknown_class", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.Class = 9
			return in
		}},
		{name: "missing fence", wantErr: "expected_revision_required", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.ExpectedRevision = nil
			return in
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := store.MutateCrosslink(ctx, testCase.mutate(crosslinkLink("r1", 0, 0.5)))
			if err == nil {
				t.Fatalf("%s must refuse", testCase.name)
			}
			code, cause := crosslinkCause(t, err)
			if code != seam.CodeProtocolUnqualified || cause != testCase.wantErr {
				t.Fatalf("unexpected refusal for %s: %s / %s", testCase.name, code, cause)
			}
		})
	}

	// A missing endpoint memory is a stale endpoint, not a protocol error.
	missing := crosslinkLink("r2", 0, 0.5)
	missing.TargetID = 404
	if _, err := store.MutateCrosslink(ctx, missing); err == nil {
		t.Fatal("a missing endpoint memory must refuse")
	} else if code, cause := crosslinkCause(t, err); code != seam.CodeGenerationStale || cause != "memory_missing" {
		t.Fatalf("unexpected endpoint refusal: %s / %s", code, cause)
	}
}
