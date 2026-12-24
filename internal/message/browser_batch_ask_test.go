package message

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/browser"
)

type batchAsk struct {
	authority *Authority
	asked     int
}

func (a *batchAsk) Evaluate(req toolperm.Request) toolperm.Verdict {
	if req.Subject() == "browser.evaluate" {
		return toolperm.Verdict{Outcome: toolperm.Ask, Source: "rule", Reason: "ask"}
	}
	return toolperm.Verdict{Outcome: toolperm.Allow, Source: "default"}
}

func (a *batchAsk) Ask(_ context.Context, req toolperm.Request, _ toolperm.Verdict, _ string) (toolperm.Decision, error) {
	a.asked++
	if !a.authority.IsOperatorWaiting("op", req.ToolCallID) {
		return toolperm.Decision{}, errors.New("the batch was not parked for its step's card")
	}
	return toolperm.Decision{Allowed: true, Choice: toolperm.ChoiceOnce}, nil
}

type batchAskDOM struct{ browser.DOM }

var batchAskDocument = seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c"}

func (batchAskDOM) BatchProbe(context.Context, string) (string, seam.BrowserReadContext, error) {
	return "ok", batchAskDocument, nil
}

func (batchAskDOM) Evaluate(context.Context, *seam.BrowserReadContext, string) (dom.Evaluation, error) {
	return dom.Evaluation{Context: batchAskDocument, Value: "1"}, nil
}

func (batchAskDOM) SelectOption(context.Context, *seam.BrowserReadContext, string, string, string, string) (dom.OptionSelection, error) {
	return dom.OptionSelection{}, errors.New("unused")
}

// A batch step that asks parks the batch's own admitted host call. Waiting
// for that call to drain would never end.
func TestBrowserBatchStepAskParksRealHostFence(t *testing.T) {
	op := testWaitingOp("op")
	op.journalAdmitted, op.standingAgentID, op.conversationID = true, "agent", "conversation"
	a := testOperatorAuthority(map[seam.OpaqueID]*opState{"op": op})
	ask := &batchAsk{authority: a}
	family := &browser.Family{DOM: batchAskDOM{}, AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil },
		Document: func(context.Context) (browser.DocumentIdentity, error) {
			return browser.DocumentIdentity{URL: "https://example.test/", Document: "1"}, nil
		}}
	reg := tools.NewRegistry()
	reg.MustMountFamily(tools.BrowserFamily, tools.Member{Def: browser.FamilyDefinition(), Handler: family.Dispatch})
	reg.SetPermissions(ask, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
		AcceptedOrigin: &seam.AcceptedOrigin{Kind: "local-gui"}, StandingAgentID: "agent", OperationID: "op",
		ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation"},
		EnterTool:          a.enterTool(op), ParkForOperator: a.parkRunningTool(op)})
	result, err := reg.Run(ctx, tools.ToolCall{ID: "batch-call", Name: "browser",
		Arguments: json.RawMessage(`{"action":"batch","actions":[{"action":"evaluate","script":"1"},{"action":"evaluate","script":"2"}]}`)})
	if err != nil || result.IsError || ask.asked != 2 {
		t.Fatalf("asked=%d err=%v result=%+v", ask.asked, err, result)
	}
	if op.hostCalls != 0 || a.IsOperatorWaiting("op", "batch-call") {
		t.Fatalf("host fence did not balance: calls=%d waiting=%v", op.hostCalls, a.IsOperatorWaiting("op", "batch-call"))
	}
}
