package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
)

func TestSummaryInstructionReceiptNamesInstructionUsed(t *testing.T) {
	for _, tc := range []struct{ name, instruction, version, sha string }{
		{"full brief", contextSummaryInstruction, contextbrief.Version, contextbrief.Digest(contextbrief.SummaryInstruction)},
		{"compact brief", contextbrief.CompactSummaryInstruction, contextbrief.CompactVersion, contextbrief.Digest(contextbrief.CompactSummaryInstruction)},
		{"legacy", legacyContextSummaryInstruction, legacySummaryInstructionVersion, legacySummaryFormat.sha256},
	} {
		version, sha, ok := SummaryInstructionReceipt(tc.instruction)
		if !ok || version != tc.version || sha != tc.sha {
			t.Fatalf("%s: got %q %q ok=%v, want %q %q", tc.name, version, sha, ok, tc.version, tc.sha)
		}
	}
	if contextbrief.Digest(contextbrief.SummaryInstruction) == contextbrief.Digest(contextbrief.CompactSummaryInstruction) {
		t.Fatal("full and compact instructions share a digest")
	}
	if v, s, ok := SummaryInstructionReceipt("some other prompt"); ok || v != "" || s != "" {
		t.Fatalf("unknown instruction resolved to %q %q", v, s)
	}
	if v, _, ok := SummaryInstructionReceipt(""); ok || v != "" {
		t.Fatal("empty instruction resolved")
	}
}

func TestCompactInstructionIsBriefFormatButViewMappingUnchanged(t *testing.T) {
	f, ok := summaryFormatForInstruction(contextbrief.CompactSummaryInstruction)
	if !ok || !f.brief() || f.keepSkillsIndex {
		t.Fatalf("compact format %+v ok=%v", f, ok)
	}
	if legacySummaryFormat.brief() || !briefSummaryFormat.brief() {
		t.Fatal("brief() classification wrong for legacy/full")
	}
	// A new-format view still maps to the full brief; only the instruction
	// actually sent can say compact.
	if got := summaryFormatFor("any-new-view"); got.version != contextbrief.Version {
		t.Fatalf("new view mapped to %s", got.version)
	}
}
