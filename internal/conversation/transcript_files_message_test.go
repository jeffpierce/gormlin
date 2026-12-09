package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestReadMessageUsesExactCommittedIndexReference(t *testing.T) {
	ctx := context.Background()
	files, id, req := localCommitFixture(t)
	if _, err := commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	ref, err := files.readTranscriptRef(ctx, id, "message", req.UserMessage.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	message, err := files.ReadMessage(ctx, id, ref)
	if err != nil || message.MessageID != req.UserMessage.MessageID {
		t.Fatalf("committed message = %q, err=%v", message.MessageID, err)
	}
	body, err := files.ReadEntry(ctx, id, ref)
	if err != nil || !json.Valid(body) {
		t.Fatalf("committed entry body valid=%v, err=%v", json.Valid(body), err)
	}

	provisional := req.AssistantMessage
	provisional.ConversationID, provisional.MessageID = id, "provisional-message"
	provisional.Content = json.RawMessage(`{"blocks":[]}`)
	_, provisionalRef, err := files.AppendMessage(ctx, provisional, 2, "assistant", "provisional-op")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.ReadMessage(ctx, id, provisionalRef); err == nil {
		t.Fatal("ReadMessage returned a provisional message")
	}
	if _, err := files.ReadEntry(ctx, id, provisionalRef); err == nil {
		t.Fatal("ReadEntry returned a provisional message")
	}

	path, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(`{"torn":`)); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := files.ReadMessage(ctx, id, ref); !hasTranscriptCause(err, transcriptIndexTailIncomplete) {
		t.Fatalf("strict torn tail cause = %v, want %s", err, transcriptIndexTailIncomplete)
	}
	t.Log("exact committed message and entry read; provisional refs and strict torn tail refused")
}

func TestReadMessageRefusesDuplicateEntryID(t *testing.T) {
	ctx := context.Background()
	files, id, req := localCommitFixture(t)
	if _, err := commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	ref, err := files.readTranscriptRef(ctx, id, "message", req.UserMessage.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	path, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	first, _, ok := bytesCutLine(raw)
	if !ok {
		t.Fatal("fixture transcript has no complete line")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(first); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = files.ReadMessage(ctx, id, ref)
	if !hasTranscriptCause(err, transcriptIndexEvidenceUnreadable) {
		t.Fatalf("duplicate entry refusal = %v", err)
	}
	t.Log("duplicate exact entry ID refused while acquiring the indexed cut")
}

func bytesCutLine(raw []byte) ([]byte, []byte, bool) {
	for i, b := range raw {
		if b == '\n' {
			return raw[:i+1], raw[i+1:], true
		}
	}
	return nil, raw, false
}

func hasTranscriptCause(err error, cause transcriptIndexCause) bool {
	var indexErr *transcriptIndexError
	return errors.As(err, &indexErr) && indexErr.Cause == cause
}
