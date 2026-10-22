package palace

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStandingAgentRefusalMessagesExplainSourceRepairWithoutBody(t *testing.T) {
	source := standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_capture_source_invalid")
	if !strings.Contains(source.Message, "memory_type=agent_def") || !strings.Contains(source.Message, "definition.standing_agent_id") {
		t.Fatalf("source refusal is not actionable: %+v", source)
	}
	body, refusal := decodeStandingAgentMemory(Memory{Subject: "clock-smoke", Content: "unparseable private instruction payload"})
	if body != nil || refusal == nil || !strings.Contains(refusal.Message, "Body format detail: malformed field at line 1") || strings.Contains(refusal.Message, "private instruction payload") {
		t.Fatalf("TOON refusal must identify safe parse cause only: body=%+v refusal=%+v", body, refusal)
	}
	missing := standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_body_not_electable")
	if !strings.Contains(missing.Message, "name, enabled, and standing") {
		t.Fatalf("incomplete body refusal is not actionable: %+v", missing)
	}
}
