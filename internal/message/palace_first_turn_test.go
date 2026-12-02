package message

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// w2ctx2 delta 4: the meter's estimate and the send decide 'first turn' with
// one definition. On 438aa4c41 the meter also required no recovered earlier
// attempt, so on a retried first turn it estimated a 16 KiB later turn while
// the send bootstrapped with 26 KiB. And (w2ctx review C1) the estimate hands
// Palace no previous turn to retrieve with; the send does.
func TestEstimateAndSendAgreeOnFirstTurnAndOnlySendHasPreviousTurn(t *testing.T) {
	var got []seam.PalaceTurnContextRequest
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a.palaceTurnContext = palaceTurnContextFunc(func(_ context.Context, in seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
		got = append(got, in)
		return seam.PalaceTurnContext{}, nil
	})
	definition := &seam.StandingAgentDefinition{Standing: true}
	cmd := seam.SendCommand{ConversationID: "retried", StandingAgentID: "agent:prime:main", Input: seam.TextContent("Yes, do it.")}
	retried := seam.Transcript{Recovery: &seam.HarnessRecovery{AttemptCount: 1, Previous: &seam.HarnessPreviousTurn{Outcome: seam.OutcomeFailed}}}
	var req seam.DispatchRequest
	settings := seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull}
	if err := a.nextRequestHostBlocks(context.Background(), seam.ConfigRevisionInt(1), settings, cmd, definition, retried, &req); err != nil {
		t.Fatal(err)
	}
	job := &dispatchJob{op: &opState{operationID: "send"}, cmd: cmd, agentDefinition: definition}
	a.addAutomaticPalaceContext(context.Background(), job, &seam.DispatchRequest{History: retried})
	if len(got) != 2 || !got[0].Estimate || got[1].Estimate || got[0].Bootstrap != got[1].Bootstrap || !got[1].Bootstrap {
		t.Fatalf("retried first turn: estimate %+v, send %+v", got[0], got[1])
	}
	later := seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("the transient WARN, is that right?"),
		Response: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "Options: A) demote B) streak"}}}}}}
	got = nil
	if err := a.nextRequestHostBlocks(context.Background(), seam.ConfigRevisionInt(1), settings, cmd, definition, later, &req); err != nil {
		t.Fatal(err)
	}
	a.addAutomaticPalaceContext(context.Background(), job, &seam.DispatchRequest{History: later})
	if len(got) != 2 || got[0].Bootstrap || got[1].Bootstrap {
		t.Fatalf("later turn bootstrapped: %+v", got)
	}
	if got[0].Previous.QueryText() != "" || got[1].Previous.QueryText() == "" {
		t.Fatalf("estimate previous %q, send previous %q", got[0].Previous.QueryText(), got[1].Previous.QueryText())
	}
}
