package palace

// Provenance: ported from the earlier implementation (2026-09-21). Same
// header as recall_anchor_parser.go. Adaptation: none; assertions port
// verbatim since Parse's signature and behavior are unchanged.

import (
	"strings"
	"testing"
)

func TestParseAllAnchorKinds(t *testing.T) {
	input := "prime:178 TIX-4 internal\\palace\\engine_recall.go recallLocked RecallWithVector \"database is locked\" 03F5A6F v0.1.0-615-g03f5a6f"
	want := []struct {
		kind, normalized, original string
	}{
		{string(AnchorKindDBID), "prime:178", "prime:178"},
		{string(AnchorKindTicket), "TIX-4", "TIX-4"},
		{string(AnchorKindPath), "internal/palace/engine_recall.go", `internal\palace\engine_recall.go`},
		{string(AnchorKindSymbol), "recallLocked", "recallLocked"},
		{string(AnchorKindSymbol), "RecallWithVector", "RecallWithVector"},
		{string(AnchorKindQuotedError), "database is locked", `"database is locked"`},
		{string(AnchorKindSHA), "03f5a6f", "03F5A6F"},
		{string(AnchorKindVersion), "v0.1.0-615-g03f5a6f", "v0.1.0-615-g03f5a6f"},
	}

	got := Parse(input)
	if len(got) != len(want) {
		t.Fatalf("Parse returned %d anchors, want %d: %+v", len(got), len(want), got)
	}
	for i, expected := range want {
		anchor := got[i]
		if string(anchor.Kind) != expected.kind || anchor.Normalized != expected.normalized {
			t.Errorf("anchor %d = %+v, want kind=%q normalized=%q", i, anchor, expected.kind, expected.normalized)
		}
		if original := input[anchor.Start:anchor.End]; original != expected.original {
			t.Errorf("anchor %d span = %q, want %q", i, original, expected.original)
		}
	}
}

func TestParseIsDeploymentNeutral(t *testing.T) {
	got := Parse("alpha:12 ZED-7")
	if len(got) != 2 {
		t.Fatalf("Parse returned %d anchors, want 2: %+v", len(got), got)
	}
	if got[0].Kind != AnchorKindDBID || got[0].Normalized != "alpha:12" {
		t.Errorf("database anchor = %+v", got[0])
	}
	if got[1].Kind != AnchorKindTicket || got[1].Normalized != "ZED-7" {
		t.Errorf("ticket anchor = %+v", got[1])
	}
}

func TestParsePlainProseHasNoAnchors(t *testing.T) {
	if got := Parse("ordinary prose about the parser's input doesn't have exact identifiers"); len(got) != 0 {
		t.Fatalf("plain prose produced anchors: %+v", got)
	}
}

// An acronym's plural is prose, not a code symbol; an acronym boundary
// followed by a word still is (whiffs round 2, the 12:45 LLMs case).
func TestParseAcronymPluralIsNotASymbol(t *testing.T) {
	if got := Parse("LLMs rarely open PRs or DAGs"); len(got) != 0 {
		t.Fatalf("acronym plurals produced anchors: %+v", got)
	}
	if got := Parse("HTTPServer OAuth"); len(got) != 2 {
		t.Fatalf("acronym-then-word symbols = %+v, want HTTPServer and OAuth", got)
	}
	// One lowercase letter that is not a plural 's' is still a symbol
	// (w2rank_review2 R4: c25eb8ffe lost these three).
	for _, symbol := range []string{"IPv4", "IPv6", "WSLg"} {
		if got := Parse("check " + symbol + " here"); len(got) != 1 || got[0].Kind != AnchorKindSymbol || got[0].Normalized != symbol {
			t.Fatalf("%s anchors = %+v, want one symbol anchor", symbol, got)
		}
	}
}

func TestParseReturnsByteSpans(t *testing.T) {
	input := "prefix recallLocked suffix"
	got := Parse(input)
	if len(got) != 1 {
		t.Fatalf("Parse returned %d anchors, want 1: %+v", len(got), got)
	}
	if got[0].Start != strings.Index(input, "recallLocked") ||
		got[0].End != got[0].Start+len("recallLocked") {
		t.Fatalf("span = [%d,%d), want the byte span of recallLocked", got[0].Start, got[0].End)
	}
}
