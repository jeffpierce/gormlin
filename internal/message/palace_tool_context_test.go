package message

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// heldToolLookup answers only once it is released.
type heldToolLookup struct {
	palaceTurnContextFunc
	release chan struct{}
}

func (h heldToolLookup) LookupPalaceForTools(context.Context, seam.PalaceTurnContextRequest) (seam.PalaceToolContext, error) {
	<-h.release
	return shownOnce{}, nil
}

type shownOnce struct{}

func (shownOnce) Show() (string, []seam.PalaceShownMemory) {
	return "fixture-memory", []seam.PalaceShownMemory{{Database: "fixture", MemoryID: 7}}
}

// A Palace lookup never holds up the tool it runs beside: the tool's result
// goes to the model without it, and the memory rides on the next one.
func TestToolPalaceLookupNeverHoldsUpTheTool(t *testing.T) {
	held := heldToolLookup{release: make(chan struct{})}
	a := &Authority{log: quietLog(), palaceTurnContext: held}
	job := &dispatchJob{op: &opState{}, keyframe: &harnessKeyframeParts{sent: true}}
	req := seam.DispatchRequest{WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 2}}}}
	_, sink := newTestSink()
	act := ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{{ID: "call", Name: "act", Arguments: []byte(`{"title":"fixture"}`)}}}
	rounds := 0
	_, _, err := RunToolLoop(fullTierCtx(), ToolLoopParams{Sink: sink, Registry: tools.NewRegistry(), Log: quietLog(),
		OnBatch: func(calls []tools.ToolCall) {
			if rounds == 0 {
				a.startToolPalaceLookup(context.Background(), job, calls)
			}
		},
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			rounds++
			a.deliverToolPalace(job, &req)
			if rounds == 1 {
				if len(req.HostPromptAppends) != 0 || len(job.toolPalace) != 1 {
					t.Errorf("unfinished lookup: appends=%+v pending=%d", req.HostPromptAppends, len(job.toolPalace))
				}
				close(held.release)
				select {
				case <-job.toolPalace[0].done:
				case <-time.After(10 * time.Second):
					t.Error("released lookup did not finish")
				}
				return act, nil
			}
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		}}, act)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.HostPromptAppends) != 1 || !strings.Contains(req.HostPromptAppends[0].Text, "fixture-memory") || req.HostPromptAppends[0].AfterSequence != 2 {
		t.Fatalf("memory did not ride on the next tool result: %+v", req.HostPromptAppends)
	}
}
