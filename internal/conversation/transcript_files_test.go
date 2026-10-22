package conversation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTranscriptFilesReuseSyncedMessageAndRecoverTornTail(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "transcripts")
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	keyframe := "exact sent frame"
	first, ref, err := files.AppendMessage(ctx, Message{MessageID: "message-original", ConversationID: "conversation-a",
		Content: json.RawMessage(`{"blocks":[{"type":"text","text":"answer"}]}`), SentKeyframe: &keyframe}, 4, "assistant", "operation-a")
	if err != nil {
		t.Fatal(err)
	}
	retry, retryRef, err := files.AppendMessage(ctx, Message{MessageID: "fresh-retry-id", ConversationID: "conversation-a",
		Content: json.RawMessage(`{"blocks":[{"type":"text","text":"answer"}]}`), SentKeyframe: &keyframe}, 4, "assistant", "operation-a")
	if err != nil {
		t.Fatal(err)
	}
	if retry.MessageID != first.MessageID || retry.MessageID != "message-original" || retryRef != ref {
		t.Fatalf("retry identity/ref = %q/%+v, want original %q/%+v", retry.MessageID, retryRef, first.MessageID, ref)
	}
	read, err := files.ReadMessage(ctx, "conversation-a", ref)
	if err != nil {
		t.Fatal(err)
	}
	if read.SentKeyframe == nil || *read.SentKeyframe != keyframe || string(read.Content) != string(first.Content) {
		t.Fatalf("read canonical message lost content/host metadata: %+v", read)
	}
	path, _, err := files.path("conversation-a")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"partial":`); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	files, err = NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	result := json.RawMessage(`{"operation_id":"operation-b","response":{"blocks":[]}}`)
	resultRef, err := files.AppendResult(ctx, "conversation-a", "operation-b", 5, digestID(string(result)), result, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := files.ReadEntry(ctx, "conversation-a", resultRef)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != string(result) {
		t.Fatalf("read result body = %s, want %s", body, result)
	}
}
