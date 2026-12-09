package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFindResultRequiresSameCutCommittedMembership(t *testing.T) {
	ctx := context.Background()
	files, id, req := localCommitFixture(t)
	if _, err := commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, found, err := files.FindResult(ctx, id, req.OperationID, 1)
	var result seam.Result
	if err := json.Unmarshal(got, &result); err != nil {
		t.Fatal(err)
	}
	if err != nil || !found || string(result.OperationID) != req.OperationID || string(result.ConversationID) != id || result.Outcome != seam.OutcomeCompleted {
		t.Fatalf("committed result found=%v err=%v got=%s", found, err, got)
	}

	provisional, err := files.AppendResult(ctx, id, "op-provisional", 0, json.RawMessage(`{}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result, found, err := files.FindResult(ctx, id, "op-provisional", 0); err != nil || found || result != nil {
		t.Fatalf("provisional result=%s found=%v err=%v ref=%+v", result, found, err, provisional)
	}

	provisionalMessage := req.UserMessage
	provisionalMessage.ConversationID = id
	provisionalMessage.MessageID = string(seam.NewOpaqueID())
	if _, _, err := files.AppendMessage(ctx, provisionalMessage, 2, "user", "op-provisional-message"); err != nil {
		t.Fatal(err)
	}
	lines, err := files.Lines(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var sawProvisional bool
	for _, raw := range lines {
		var line transcriptFileLine
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatal(err)
		}
		if line.Kind == "message" && line.ConversationGeneration == 2 {
			sawProvisional = true
		}
	}
	if !sawProvisional {
		t.Fatal("canonical line inspection omitted a provisional message")
	}
}

func TestFindResultStrictlyRefusesTornTail(t *testing.T) {
	ctx := context.Background()
	files, id, req := localCommitFixture(t)
	if _, err := commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	path, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(`{"partial":`)); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, found, err := files.FindResult(ctx, id, req.OperationID, 1); found || err == nil {
		t.Fatalf("torn strict read found=%v err=%v", found, err)
	} else {
		var indexErr *transcriptIndexError
		if !errors.As(err, &indexErr) || indexErr.Cause != transcriptIndexTailIncomplete {
			t.Fatalf("torn strict read cause=%T %v", err, err)
		}
	}
}
