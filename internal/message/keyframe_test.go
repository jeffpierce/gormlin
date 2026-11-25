package message

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/assets"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestKeyframeRendersCompactQuarryFormat(t *testing.T) {
	zone := time.FixedZone("PDT", -7*3600)
	previousAt := time.Date(2026, 9, 22, 21, 0, 0, 0, zone)
	now := previousAt.Add(3*time.Minute + 12*time.Second)
	history := seam.Transcript{Recovery: &seam.HarnessRecovery{Previous: &seam.HarnessPreviousTurn{
		Outcome: seam.OutcomeFailed, LastMessageAt: previousAt,
		ToolCalls: 3, ToolReturned: 2, ToolUnknown: 1, ToolCountsKnown: true,
	}}}
	frame := formatHarnessKeyframe(now, history, seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"}, seam.PermissionTierPlan, "high", seam.ContextWindowMeasurement{})
	want := "[hs Tue 2026-09-22T21:03PDT +3m | claude-opus-5-5 @high | ctx ? | mode:plan | " + assets.BuildVersion + "]"
	if frame != want {
		t.Fatalf("compact keyframe mismatch:\n got: %s\nwant: %s", frame, want)
	}
	for _, forbidden := range []string{"context trimmed", "prev turn", "tool calls", "CONTROLLED COMPACTION", "Gormlin harness keyframe"} {
		if strings.Contains(frame, forbidden) {
			t.Fatalf("keyframe contains unrequested metadata %q: %s", forbidden, frame)
		}
	}
}

func TestKeyframeFreshAndUnknownContextAreConcise(t *testing.T) {
	now := time.Date(2026, 9, 22, 21, 3, 12, 0, time.UTC)
	fresh := formatHarnessKeyframe(now, seam.Transcript{}, seam.BindingCoordinate{}, seam.PermissionTierFull, "", seam.ContextWindowMeasurement{Reason: "no_request_observed"})
	if !strings.Contains(fresh, "| - @- | ctx 0% | mode:full |") || strings.Contains(fresh, "+0s") {
		t.Fatalf("fresh conversation did not render its zero reading without a synthetic delta: %s", fresh)
	}
	history := seam.Transcript{Recovery: &seam.HarnessRecovery{Previous: &seam.HarnessPreviousTurn{
		Outcome: seam.OutcomeFailed, LastMessageAt: now.Add(-time.Minute), ToolCalls: 3,
	}}}
	unknown := formatHarnessKeyframe(now, history, seam.BindingCoordinate{}, "", "", seam.ContextWindowMeasurement{})
	if !strings.Contains(unknown, "- @- | ctx ? | mode:? |") || strings.Contains(unknown, "unknown") || strings.Contains(unknown, "tool calls") {
		t.Fatalf("unmeasured value gained explanatory metadata: %s", unknown)
	}
	resuming := formatHarnessKeyframe(now, history, seam.BindingCoordinate{}, "", "", seam.ContextWindowMeasurement{Reason: "no_request_observed"})
	if strings.Contains(resuming, "ctx 0%") || !strings.Contains(resuming, "ctx no request yet") {
		t.Fatalf("resuming conversation used the fresh-session zero: %s", resuming)
	}
}

func TestHarnessKeyframeRendersOnlyMeasuredExactContext(t *testing.T) {
	now := time.Date(2026, 9, 23, 1, 45, 0, 0, time.FixedZone("PDT", -7*3600))
	used, window := int64(13800), int64(1000000)
	frame := formatHarnessKeyframe(now, seam.Transcript{}, seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"}, "", "high",
		seam.ContextWindowMeasurement{Status: "observed", InputTokens: &used, WindowTokens: &window}, 0)
	if !strings.Contains(frame, "ctx 1% used of 852k usable") || strings.Contains(frame, "context trimmed") {
		t.Fatalf("measured context absent or trim invented: %s", frame)
	}
	overFull := int64(1000001)
	frame = formatHarnessKeyframe(now, seam.Transcript{}, seam.BindingCoordinate{}, "", "",
		seam.ContextWindowMeasurement{Status: "observed", InputTokens: &overFull, WindowTokens: &window}, 0)
	if !strings.Contains(frame, "ctx 117% used of 852k usable") {
		t.Fatalf("over-full context was hidden instead of shown: %s", frame)
	}
}

func TestKeyframeUsesUsableThresholdAndUnknownReserve(t *testing.T) {
	now := time.Now()
	used, window := int64(37800), int64(100000)
	measurement := seam.ContextWindowMeasurement{Status: "observed", InputTokens: &used, WindowTokens: &window}
	// 48k + 10% would exceed half of a 100k window; the reserve caps at half.
	frame := formatHarnessKeyframe(now, seam.Transcript{}, seam.BindingCoordinate{}, "", "", measurement, 1000)
	if !strings.Contains(frame, "ctx 75% used of 50k usable") || strings.Contains(frame, "COMPACTION") {
		t.Fatalf("usable context was not kept compact: %s", frame)
	}
	// A tiny window still has a budget (half), so it is a real percentage.
	smallUsed, smallWindow := int64(100), int64(1000)
	small := formatHarnessKeyframe(now, seam.Transcript{}, seam.BindingCoordinate{}, "", "", seam.ContextWindowMeasurement{
		Status: "observed", InputTokens: &smallUsed, WindowTokens: &smallWindow})
	if !strings.Contains(small, "ctx 20% used of 500 usable") {
		t.Fatalf("small window lost its usable budget: %s", small)
	}
}

func TestKeyframeLabelsConfiguredBudgetAndKeepsProviderLimit(t *testing.T) {
	used, providerWindow, configured := int64(150000), int64(1000000), int64(200000)
	measurement := seam.ContextWindowMeasurement{Status: "observed", InputTokens: &used,
		WindowTokens: &providerWindow, ConfiguredWindowTokens: &configured}
	frame := formatHarnessKeyframe(time.Now(), seam.Transcript{}, seam.BindingCoordinate{}, "", "", measurement)
	if !strings.Contains(frame, "ctx 113% used of 132k usable") || strings.Contains(frame, "agent-configured window") {
		t.Fatalf("configured budget was ignored or presented as a provider measurement: %s", frame)
	}
}

func TestNewStampLeavesSavedHistoricalKeyframeBytesUnchanged(t *testing.T) {
	old := "[Gormlin harness keyframe v1: previous exact sent bytes | context trimmed: unknown]"
	history := seam.Transcript{Entries: []seam.TranscriptEntry{{
		Input: seam.TextContent("old question"), SentKeyframe: &old,
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{
			Role: seam.WorkingTurnUser, Content: seam.TextContent("old question"),
		}}},
	}}}
	before := *history.Entries[0].SentKeyframe
	projected := history.WithRetainedSentKeyframes()
	if got := projected.Entries[0].WorkingTurns.Turns[0].Content.Blocks[1].Text; got != "\n\n"+before {
		t.Fatalf("historical request projection changed old sent bytes: %q", got)
	}
	now := time.Date(2026, 9, 22, 21, 3, 12, 0, time.UTC)
	_ = formatHarnessKeyframe(now, history, seam.BindingCoordinate{VendorModelID: "model"}, "", "high", seam.ContextWindowMeasurement{})
	if *history.Entries[0].SentKeyframe != before {
		t.Fatalf("new frame formatting rewrote the stored historical frame: %q", *history.Entries[0].SentKeyframe)
	}
}
