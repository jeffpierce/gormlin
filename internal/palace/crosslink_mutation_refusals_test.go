package palace

// crosslink_mutation_refusals_test.go — the protocol refusal table for
// gormlin.palace.crosslink.mutate.v1. Split from crosslink_mutation_test.go at a
// function boundary for the 300-line bound; that file's header governs both, and
// its fixture helpers are shared.

import (
	"strings"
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
		{name: "oversize relation", wantErr: "relation_invalid", mutate: func(in seam.PalaceCrosslinkMutation) seam.PalaceCrosslinkMutation {
			in.RelationType = strings.Repeat("x", maxGraphRelation+1)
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

	for _, in := range []seam.PalaceCrosslinkMutation{crosslinkLink("gated-link", 0, 1), crosslinkUnlink("gated-unlink", 0)} {
		in.RelationType = RelationDerivedFrom
		_, err := store.MutateCrosslink(ctx, in)
		code, cause := crosslinkCause(t, err)
		if code != seam.CodeProtocolUnqualified || cause != "relation_gated" ||
			!strings.Contains(err.Error(), `"derived_from" is inactive`) || !strings.Contains(err.Error(), RelationRelatesTo) {
			t.Fatalf("%s gated relation refusal = %v", in.Action, err)
		}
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
