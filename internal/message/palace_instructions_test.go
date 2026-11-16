package message

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The per-turn receipt says whether the person's name went with the agent's
// entries and how long it is, and never the name.
func TestStandingAgentReceiptCarriesOnlyWhetherTheNameIsSet(t *testing.T) {
	var logs bytes.Buffer
	a := &Authority{log: slog.New(slog.NewJSONHandler(&logs, nil))}
	job := &dispatchJob{op: &opState{operationID: "turn"}, cmd: seam.SendCommand{ConversationID: "c"},
		agentDefinition: &seam.StandingAgentDefinition{StandingAgentID: seam.StandingAgentID, Instructions: "Soul:\nS", PersonName: "Zoë"}}
	a.logPalaceInstructions(job)
	out := logs.String()
	if !strings.Contains(out, `"person_name_set":true`) || !strings.Contains(out, `"person_name_chars":3`) {
		t.Fatalf("receipt lacks the name facts: %s", out)
	}
	if strings.Contains(out, "Zoë") || strings.Contains(out, `Zoë`) {
		t.Fatalf("the name reached the log: %s", out)
	}
}
