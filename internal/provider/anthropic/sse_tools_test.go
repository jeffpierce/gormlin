package anthropic

import (
	"strings"
	"testing"
)

func TestToolAccumulatorRejectsInvalidAndDuplicateProviderIdentity(t *testing.T) {
	cases := []struct {
		name string
		id   string
		tool string
	}{
		{name: "empty id", tool: "lookup"},
		{name: "control id", id: "tool\n1", tool: "lookup"},
		{name: "oversized id", id: strings.Repeat("i", maxToolIdentityBytes+1), tool: "lookup"},
		{name: "empty name", id: "tool-1"},
		{name: "control name", id: "tool-2", tool: "look\x00up"},
		{name: "oversized name", id: "tool-3", tool: strings.Repeat("n", maxToolIdentityBytes+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set := newToolAccumulatorSet()
			if _, err := set.start(0, tc.id, tc.tool, nil); err == nil {
				t.Fatalf("start accepted invalid identity")
			}
		})
	}

	set := newToolAccumulatorSet()
	if _, err := set.start(0, "provider-tool-1", "lookup", nil); err != nil {
		t.Fatalf("first tool: %v", err)
	}
	if _, err := set.start(1, "provider-tool-1", "other", nil); err == nil {
		t.Fatalf("duplicate provider id accepted")
	}
}
