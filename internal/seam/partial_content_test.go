package seam

import (
	"strings"
	"testing"
)

func TestRetainedInterruptedContentDistinguishesStoppedTool(t *testing.T) {
	failure := TypedError{Code: CodeStreamTerminalLost,
		UnderlyingCause: UnderlyingCause{Type: "host_stopped_during_turn"}}
	blocks := []ContentBlock{{Type: ContentBlockToolUse, ToolCall: &ToolCall{ID: "call-1", Name: "exec"}}}

	content := RetainedInterruptedContent(blocks, nil, failure)
	var text strings.Builder
	for _, block := range content.Blocks {
		text.WriteString(block.Text)
	}
	got := text.String()
	if !strings.Contains(got, "Gormlin stopped while exec was running; the command's result is unknown and it was not run again.") {
		t.Fatalf("missing interrupted command notice: %q", got)
	}
	if strings.Contains(got, "provider stopped before its final result was received") {
		t.Fatalf("tool interruption was labeled as a provider outcome: %q", got)
	}
}

func TestRetainedInterruptedContentKeepsProviderUncertaintyWithoutOpenTool(t *testing.T) {
	failure := TypedError{Code: CodeStreamTerminalLost,
		UnderlyingCause: UnderlyingCause{Type: "host_stopped_during_turn"}}
	content := RetainedInterruptedContent(nil, nil, failure)
	if len(content.Blocks) != 1 || !strings.Contains(content.Blocks[0].Text, "The provider stopped before its final result was received.") {
		t.Fatalf("provider interruption notice = %+v", content.Blocks)
	}
}
