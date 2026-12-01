package artifact

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestCreateUpdateGetKeepsImmutableVersions(t *testing.T) {
	root := t.TempDir()
	store := &Store{Root: root + "/records", Objects: objects.Store{Root: root + "/objects"}}
	id := strings.Repeat("a", 32)
	first, err := store.Create(context.Background(), id, "Plan", "markdown", "first", "conversation", "agent", "op1")
	if err != nil || first.Version.Version != 1 {
		t.Fatalf("create: %+v %v", first, err)
	}
	second, err := store.Update(context.Background(), id, "", "", "second", "conversation", "agent", "op2")
	if err != nil || second.Version.Version != 2 || second.Title != "Plan" {
		t.Fatalf("update: %+v %v", second, err)
	}
	got, err := store.Get(context.Background(), id, 1)
	if err != nil || got.Content != "first" || got.Digest != first.Digest {
		t.Fatalf("get v1: %+v %v", got, err)
	}
}

func TestHandlerReturnsTypedDisallowedKind(t *testing.T) {
	store := &Store{Root: t.TempDir(), Objects: objects.Store{Root: t.TempDir()}}
	args, _ := json.Marshal(request{Action: "create", Title: "bad", Kind: "script", Content: "x"})
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation", StandingAgentID: "agent", ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation"}})
	_, err := Handler(store)(ctx, tools.ToolCall{ID: "call", Arguments: args})
	if err == nil || !strings.Contains(err.Error(), "ERR-ARTIFACT-DISALLOWED-KIND") {
		t.Fatalf("expected typed kind rejection, got %v", err)
	}
}

func TestRegisteredArtifactToolReturnsConversationCardReceipt(t *testing.T) {
	root := t.TempDir()
	store := &Store{Root: root + "/records", Objects: objects.Store{Root: root + "/objects"}}
	registry := tools.NewRegistry(tools.AllowAllLocal{})
	registry.RegisterRich(Definition(), Handler(store))
	call := tools.ToolCall{ID: "tool-call", Name: "artifact", Arguments: json.RawMessage(`{"action":"create","title":"Hello","kind":"html","content":"<h1>Hi</h1>"}`)}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}, StandingAgentID: "agent", OperationID: "operation", ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation"}})
	result, err := registry.Run(ctx, call)
	if err != nil || result.IsError {
		t.Fatalf("registered call failed: %+v %v", result, err)
	}
	var got Document
	if err := json.Unmarshal([]byte(result.Content), &got); err != nil {
		t.Fatal(err)
	}
	if got.Title != "Hello" || got.Content != "<h1>Hi</h1>" || got.Version.Version != 1 {
		t.Fatalf("unexpected artifact receipt: %+v", got)
	}
}
