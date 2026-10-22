package config

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewCoAuthorLinesWholeListWireAndPatch(t *testing.T) {
	lines := []string{"Co-Authored-By: Operator One <one@example.com>"}
	patch := seam.ConfigPatch{ReviewCoAuthorLines: &lines}
	encoded, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["review_co_author_lines"]; !ok {
		t.Fatalf("config patch omitted review_co_author_lines: %s", encoded)
	}

	base := Defaults()
	base.ReviewCoAuthorLines = []string{"Co-Authored-By: Old <old@example.com>"}
	updated, err := applyPatch(base, seam.ConfigApplyCommand{Source: "test", Patch: patch})
	if err != nil || len(updated.ReviewCoAuthorLines) != 1 {
		t.Fatalf("review co-author patch failed: %+v, %v", updated.ReviewCoAuthorLines, err)
	}
	lines[0] = "Co-Authored-By: Mutated <mutated@example.com>"
	if got := updated.ReviewCoAuthorLines[0]; got != "Co-Authored-By: Operator One <one@example.com>" {
		t.Fatalf("applied config retained caller-owned slice: %q", got)
	}

	empty := []string{}
	cleared, err := applyPatch(updated, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{ReviewCoAuthorLines: &empty}})
	if err != nil || cleared.ReviewCoAuthorLines == nil || len(cleared.ReviewCoAuthorLines) != 0 {
		t.Fatalf("explicit empty list did not clear attribution: %+v, %v", cleared.ReviewCoAuthorLines, err)
	}
	if _, err := applyPatch(updated, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{ReviewCoAuthorLines: ptr([]string{"Co-Authored-By: Name <name@example.com>\nsecond line"})}}); err == nil {
		t.Fatal("multiline attribution entry was accepted")
	}
}

func TestReviewCoAuthorConfigViewKeepsEmptyListOnWire(t *testing.T) {
	encoded, err := json.Marshal(seam.ConfigView{ReviewCoAuthorLines: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	if got := string(wire["review_co_author_lines"]); got != "[]" {
		t.Fatalf("empty attribution list on config view wire = %q, want []", got)
	}
}

func ptr[T any](value T) *T { return &value }
