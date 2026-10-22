package codex

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostGoalControlSurvivesNativePlainAndImportPaths(t *testing.T) {
	events := []seam.GoalControlEvent{{Kind: seam.GoalControlResumed, GoalID: "g", GoalRevision: 3,
		CommandReceipt: &seam.GoalControlCommandReceipt{ReceiptID: "resume-receipt", Actor: seam.GoalActorOperator, Action: seam.GoalResume}}}
	req := seam.DispatchRequest{Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "native-op"}, Input: seam.TextContent("goal source")}, HostGoalControlEvents: events}
	for _, importHistory := range []bool{false, true} {
		got, err := buildContextInput(seam.Transcript{}, req.CurrentPromptInput(), importHistory)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, seam.HostGoalControlBegin) || !strings.Contains(got, "resume-receipt") {
			t.Fatal("native current-user input lost the host lifecycle control")
		}
		if !importHistory && got != "goal source\n\n"+seam.HostGoalControlPrompt("native-op", events, false) {
			t.Fatal("native text fast path changed or quoted the common control block")
		}
	}
}
