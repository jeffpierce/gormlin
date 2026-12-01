package message

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type artifactNestedAsk struct {
	authority *Authority
	allowed   bool
	asked     int
}

func (a *artifactNestedAsk) Evaluate(req toolperm.Request) toolperm.Verdict {
	if req.Subject() == "fs.read" {
		return toolperm.Verdict{Outcome: toolperm.Ask, Source: "rule", Reason: "ask for fs.read"}
	}
	return toolperm.Verdict{Outcome: toolperm.Allow, Source: "default"}
}

func (a *artifactNestedAsk) Ask(_ context.Context, req toolperm.Request, _ toolperm.Verdict, _ string) (toolperm.Decision, error) {
	a.asked++
	if !a.authority.IsOperatorWaiting("op", req.ToolCallID) {
		return toolperm.Decision{}, errors.New("nested artifact call was not parked for the Ask")
	}
	if !a.allowed {
		return toolperm.Decision{Choice: toolperm.ChoiceDeny, Reason: "operator denied fs.read"}, nil
	}
	return toolperm.Decision{Allowed: true, Choice: toolperm.ChoiceOnce}, nil
}

func TestArtifactNestedFsReadAskParksRealHostFence(t *testing.T) {
	for _, allow := range []bool{true, false} {
		t.Run(map[bool]string{true: "approved", false: "denied_after_ask"}[allow], func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "source.txt")
			if err := os.WriteFile(path, []byte("artifact body"), 0600); err != nil {
				t.Fatal(err)
			}
			op := testWaitingOp("op")
			op.journalAdmitted, op.standingAgentID, op.conversationID = true, "agent", "conversation"
			a := testOperatorAuthority(map[seam.OpaqueID]*opState{"op": op})
			ask := &artifactNestedAsk{authority: a, allowed: allow}
			reg := tools.NewRegistry()
			reg.RegisterRich(artifact.Definition(), artifact.Handler(&artifact.Store{
				Root: filepath.Join(root, "records"), Objects: objects.Store{Root: filepath.Join(root, "objects")},
			}))
			reg.SetPermissions(ask, nil)
			execution := tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
				AcceptedOrigin: &seam.AcceptedOrigin{Kind: "local-gui"}, StandingAgentID: "agent", OperationID: "op",
				ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation"}, WorkspaceRoot: root,
				EnterTool: a.enterTool(op), ParkForOperator: a.parkRunningTool(op)}
			ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: root})
			ctx = tools.WithExecutionContext(ctx, execution)
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			args, _ := json.Marshal(map[string]any{"action": "create", "title": "Source", "path": path})
			result, err := reg.Run(ctx, tools.ToolCall{ID: "artifact-call", Name: "artifact", Arguments: args})
			if err != nil {
				t.Fatalf("artifact call: %v", err)
			}
			if ask.asked != 1 {
				t.Fatalf("Ask invoked %d times, want 1; result=%+v", ask.asked, result)
			}
			if allow && (result.IsError || !strings.Contains(result.Content, `"schema":"gormlin.artifact.receipt.v1"`)) {
				t.Fatalf("approved nested fs.read did not create a receipt: %+v", result)
			}
			if !allow && (!result.IsError || !strings.Contains(result.Content, "ERR-TOOL-PERMISSION-DENIED")) {
				t.Fatalf("denied Ask was not refused: %+v", result)
			}
			if op.hostCalls != 0 || a.IsOperatorWaiting("op", "artifact-call") {
				t.Fatalf("host fence did not balance after Ask: calls=%d waiting=%v", op.hostCalls, a.IsOperatorWaiting("op", "artifact-call"))
			}
		})
	}
}
