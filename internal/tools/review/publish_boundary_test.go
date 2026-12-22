package review

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	changes "github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type boundaryPublisher struct{ calls int }

func (p *boundaryPublisher) Publish(context.Context, seam.DAGWorkerIdentity, string, changes.PublishRequest) (changes.Proposal, error) {
	p.calls++
	return changes.Proposal{ID: "proposal"}, nil
}

func TestProjectReviewPublishUsesReadBoundary(t *testing.T) {
	root := t.TempDir()
	credentialDir := filepath.Join(root, ".codex")
	if err := os.MkdirAll(credentialDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credentialDir, "auth.json"), []byte("credential"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("ordinary project file"), 0o600); err != nil {
		t.Fatal(err)
	}
	boundary := tools.NewReadBoundary([]string{root}, nil, tools.CredentialSources{CodexHome: credentialDir})
	accepted := &seam.AcceptedOrigin{Kind: "work"}
	execution := tools.ExecutionContext{OperationID: "operation", ToolCallID: "call", AcceptedOrigin: accepted,
		EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
			return func(context.Context) error { return nil }, nil
		}}
	publisher := &boundaryPublisher{}
	handler := Handler(publisher, workspace.Root{Path: root}, nil)
	invoke := func(path string) (tools.ToolResult, error) {
		args, _ := json.Marshal(map[string]any{"action": "publish", "intent": "inspect", "paths": []string{path}})
		ctx := workspace.WithRoot(tools.WithReadBoundary(tools.WithExecutionContext(context.Background(), execution), boundary), workspace.Root{Path: root})
		result, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: args})
		return result, err
	}
	_, denied := invoke(filepath.ToSlash(filepath.Join(".codex", "auth.json")))
	var evidence interface{ ToolFailureEvidence() *tools.Failure }
	if denied == nil || !errors.As(denied, &evidence) || evidence.ToolFailureEvidence() == nil ||
		evidence.ToolFailureEvidence().Cause.Code != seam.Code(tools.CodeToolTierDenied) ||
		evidence.ToolFailureEvidence().ReadRule == "" || evidence.ToolFailureEvidence().ReadPathClass == "" ||
		evidence.ToolFailureEvidence().ReadCause == "" || publisher.calls != 0 {
		t.Fatalf("credential changeset path was not refused with typed boundary evidence: err=%v calls=%d", denied, publisher.calls)
	}
	allowed, err := invoke("notes.txt")
	if err != nil || allowed.IsError || publisher.calls != 1 {
		t.Fatalf("ordinary project changeset path was refused: result=%+v err=%v calls=%d", allowed, err, publisher.calls)
	}
}
