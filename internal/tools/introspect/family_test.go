package introspect

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestThinkingCursorOnlyPagesCallingConversation(t *testing.T) {
	registry := tools.NewRegistry()
	reasoning := strings.Repeat("a", maxReadRunes)
	history := historyReaderFunc(func(_ context.Context, conversation, _ seam.OpaqueID) ([]Turn, error) {
		return []Turn{{Response: &seam.Content{Blocks: []seam.ContentBlock{{
			Type: seam.ContentBlockReasoning,
			Text: string(conversation) + reasoning,
		}}}}}, nil
	})
	Register(registry, NewController(Sources{Live: history}))
	read := func(conversation, cursor string) tools.ToolResult {
		return callIntrospect(t, registry, conversation, `{"action":"thinking","mode":"read","turns":[1],"cursor":"`+cursor+`","session_id":"other","limit":-1}`)
	}
	first := read("other", "")
	var page struct {
		Next string `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(first.Content), &page); err != nil || first.IsError || page.Next == "" {
		t.Fatalf("first read did not issue a cursor: %v, is_error=%t", err, first.IsError)
	}
	if next := read("other", page.Next); next.IsError || next.Content == first.Content {
		t.Fatal("matching cursor did not advance")
	}
	reasoning = "updated reasoning"
	if fresh, reset := read("other", ""), read("other", page.Next); fresh.IsError || reset.IsError || fresh.Content != reset.Content || !strings.Contains(reset.Content, reasoning) {
		t.Fatal("stale cursor did not restart after history changed")
	}
	if fresh, reset := read("caller-a", ""), read("caller-a", page.Next); fresh.IsError || reset.IsError || fresh.Content != reset.Content || !strings.Contains(reset.Content, "caller-a") {
		t.Fatal("mismatched cursor did not restart in the caller's conversation")
	}
	if malformed := read("caller-a", "bad!"); !malformed.IsError || !strings.Contains(malformed.Content, "invalid thinking cursor") {
		t.Fatal("malformed cursor did not return its failure")
	}
	badPosition := encodeThinkingCursor(thinkingCursor{Digest: strings.Repeat("0", 64), Turn: maxTurnsPerRead})
	if invalid := read("caller-a", badPosition); !invalid.IsError || !strings.Contains(invalid.Content, "invalid thinking cursor position") {
		t.Fatal("impossible page position did not return its failure")
	}
	if unscoped := read("", page.Next); !unscoped.IsError || !strings.Contains(unscoped.Content, "accepted caller conversation identity is unavailable") {
		t.Fatal("read without caller identity was admitted")
	}
	index := callIntrospect(t, registry, "caller-a", `{"action":"thinking","mode":"index","turns":[-1],"cursor":"bad!","since":"unused"}`)
	if index.IsError || !strings.Contains(index.Content, `"mode":"index"`) {
		t.Fatalf("unused thinking index arguments prevented the read: %s", index.Content)
	}
}

func TestLogsValidateOnlyArgumentsUsedByMode(t *testing.T) {
	registry := tools.NewRegistry()
	directory := t.TempDir()
	Register(registry, nil, func(context.Context) (diag.RetentionInfo, error) {
		return diag.RetentionInfo{Directory: directory, ActivePath: filepath.Join(directory, "gormlin.log")}, nil
	})
	where := callIntrospect(t, registry, "caller-a", `{"action":"logs","mode":"where","filter":"[","since":"unused","cursor":"unused","turns":[-1]}`)
	if where.IsError || !strings.Contains(where.Content, `"mode":"where"`) {
		t.Fatalf("unused log location arguments prevented the read: %s", where.Content)
	}
	search := callIntrospect(t, registry, "caller-a", `{"action":"logs","mode":"search","filter":"["}`)
	if !search.IsError || !strings.Contains(search.Content, "logs filter must be a valid regular expression") {
		t.Fatalf("invalid search filter did not return its failure: %s", search.Content)
	}
}

type historyReaderFunc func(context.Context, seam.OpaqueID, seam.OpaqueID) ([]Turn, error)

func (reader historyReaderFunc) Read(ctx context.Context, conversation, operation seam.OpaqueID) ([]Turn, error) {
	return reader(ctx, conversation, operation)
}

func callIntrospect(t *testing.T, registry *tools.Registry, conversation, args string) tools.ToolResult {
	t.Helper()
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "op", PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
		ConversationTarget: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation)},
	})
	result, err := registry.Run(ctx, tools.ToolCall{Name: "introspect", ID: "call", Arguments: json.RawMessage(args)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
