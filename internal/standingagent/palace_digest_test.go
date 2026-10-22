package standingagent

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPalaceDefinitionDigestIncludesIdentityRevisionAndPresence(t *testing.T) {
	body, err := DecodeAgentDef([]byte("name: Prime\nenabled: true\nstanding: false\n"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := PalaceDefinitionDigest("agent:prime:main", 1, body)
	if err != nil {
		t.Fatal(err)
	}
	again, err := PalaceDefinitionDigest("agent:prime:main", 1, body)
	if err != nil || first != again {
		t.Fatalf("same typed body changed digest: %q %q %v", first, again, err)
	}
	for _, tc := range []struct {
		label    string
		id       seam.OpaqueID
		revision uint64
		change   bool
	}{
		{"identity", "worker:a", 1, false},
		{"revision", "agent:prime:main", 2, false},
		{"presence", "agent:prime:main", 1, true},
	} {
		candidate := body
		if tc.change {
			candidate.Model = new(string)
		}
		digest, err := PalaceDefinitionDigest(tc.id, tc.revision, candidate)
		if err != nil || digest == first {
			t.Fatalf("%s did not change digest: %q %v", tc.label, digest, err)
		}
	}
}

func TestPalaceDefinitionDigestNeedsExplicitElectionFlags(t *testing.T) {
	body, err := DecodeAgentDef([]byte("name: Prime\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PalaceDefinitionDigest("agent:prime:main", 1, body); err == nil {
		t.Fatal("missing enabled and standing became elected defaults")
	}
}

func TestStandingAgentIDHasNoWhitespace(t *testing.T) {
	for _, id := range []seam.OpaqueID{"worker:a b", "worker:\ta", "worker:\u00a0a"} {
		if err := ValidateID(id); err == nil {
			t.Fatalf("whitespace agent ID accepted: %q", id)
		}
	}
	if err := ValidateID("worker:a"); err != nil {
		t.Fatalf("ordinary agent ID refused: %v", err)
	}
}
