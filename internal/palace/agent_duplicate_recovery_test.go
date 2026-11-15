package palace

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The structured evidence must not shorten the original operator error or
// alter its concrete type and JSON wire representation.
func TestAgentDuplicateRecoveryEvidencePreservesLiveError(t *testing.T) {
	defs := make([]Memory, 12)
	for i := range defs {
		defs[i].ID = int64(i + 1)
	}
	err := duplicateAgentDefs("agent:test", defs)
	typed, ok := err.(seam.TypedError)
	if !ok || !strings.Contains(err.Error(), "#12") || !strings.Contains(err.Error(), "12 active") {
		t.Fatalf("original typed error was changed: %v", err)
	}
	d := typed.StandingAgentDuplicate
	if d == nil || d.Total != 12 || d.Count != 8 || d.EntryIDs[0] != 1 || d.EntryIDs[7] != 8 {
		t.Fatalf("incorrect bounded producer evidence: %+v", d)
	}
	b, marshalErr := json.Marshal(typed)
	if marshalErr != nil || strings.Contains(string(b), "StandingAgentDuplicate") || strings.Contains(string(b), "EntryIDs") {
		t.Fatalf("process-only evidence escaped to wire: %s (%v)", b, marshalErr)
	}
	for _, def := range defs {
		if !strings.Contains(typed.Message, fmt.Sprintf("#%d", def.ID)) {
			t.Fatalf("live error omitted entry %d", def.ID)
		}
	}
}
