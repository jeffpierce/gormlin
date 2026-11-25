package message

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A retained tool result carries its own start, finish and duration through the
// saved JSON, and a handler-supplied duration is never overwritten.
func TestWithToolTimingSurvivesSaveAndKeepsHandlerDuration(t *testing.T) {
	started := time.Date(2026, 11, 24, 17, 0, 0, 0, time.UTC)
	got := withToolTiming(tools.ToolResult{ToolCallID: "c1", Content: "ok"}, started, 1500*time.Millisecond)
	raw, err := json.Marshal(toolResultBlock(got))
	if err != nil {
		t.Fatal(err)
	}
	var back seam.ContentBlock
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	r := back.ToolResult
	if r == nil || r.StartedAt == nil || !r.StartedAt.Equal(started) || r.CompletedAt == nil || !r.CompletedAt.Equal(started.Add(1500*time.Millisecond)) || r.DurationMS == nil || *r.DurationMS != 1500 {
		t.Fatalf("saved tool result lost its timing: %s", raw)
	}
	handler := int64(7)
	kept := withToolTiming(tools.ToolResult{ToolCallID: "c2", Content: "ok", Canonical: &seam.ToolResult{DurationMS: &handler}}, started, time.Second)
	if *kept.Canonical.DurationMS != 7 {
		t.Fatalf("handler duration overwritten: %d", *kept.Canonical.DurationMS)
	}
}

// Timing must not make two identical failures look different to the repeat-failure guard.
func TestToolFailureFingerprintIgnoresTiming(t *testing.T) {
	call := tools.ToolCall{ID: "a", Name: "probe", Arguments: json.RawMessage(`{}`)}
	one := withToolTiming(tools.ToolResult{Content: "boom", IsError: true}, time.Now(), time.Second)
	two := withToolTiming(tools.ToolResult{Content: "boom", IsError: true}, time.Now().Add(time.Hour), 9*time.Second)
	a, _ := toolFailureFingerprint(call, one)
	b, _ := toolFailureFingerprint(call, two)
	if a == "" || a != b {
		t.Fatalf("fingerprints differ: %q vs %q", a, b)
	}
}
