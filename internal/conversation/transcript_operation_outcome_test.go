package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An operation from an earlier process has no dispatch intent; its outcome is
// the result line in the transcript file.
func TestFindOperationOutcomeFromResultLine(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = files.AppendResult(ctx, "conv-a", "op-1", 1, []byte(`{"outcome":"completed"}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	outcome, at, found, err := files.FindOperationOutcome(ctx, "op-1")
	if err != nil || !found || outcome != "completed" || at.IsZero() {
		t.Fatalf("got outcome=%q at=%v found=%v err=%v", outcome, at, found, err)
	}
	if _, _, found, _ = files.FindOperationOutcome(ctx, "op-missing"); found {
		t.Fatal("an operation with no retained line must stay unknown")
	}
}

func TestFindOperationOutcomeChoosesLatestTerminalInPhysicalOrder(t *testing.T) {
	root := t.TempDir()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = files.AppendResult(ctx, "conv-a", "op-ordered", 1, json.RawMessage(`{"outcome":"old"}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	appendLaterResult(t, root, "conv-a", "op-ordered", "new")
	workCommandIndexes.Delete(summaryBookKey(root))

	reopened, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	outcome, _, found, err := reopened.FindOperationOutcome(ctx, "op-ordered")
	if err != nil || !found || outcome != "new" {
		t.Fatalf("outcome=%q found=%v err=%v; want latest physical result", outcome, found, err)
	}
}

func TestFindOperationOutcomeRefusesDuplicateAcrossConversations(t *testing.T) {
	root := t.TempDir()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, conv := range []string{"conv-a", "conv-b"} {
		if _, err = files.AppendResult(ctx, conv, "op-duplicate", 1, json.RawMessage(`{"outcome":"completed"}`), nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	workCommandIndexes.Delete(summaryBookKey(root))
	reopened, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	_, _, found, err := reopened.FindOperationOutcome(ctx, "op-duplicate")
	var indexed *transcriptIndexError
	if found || !errors.As(err, &indexed) || indexed.Cause != transcriptIndexCause("operation_outcome_duplicate") {
		t.Fatalf("found=%v err=%v; want typed duplicate refusal", found, err)
	}
}

func TestFindOperationOutcomeKeepsLegacyUnknownUnknown(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.AppendResult(context.Background(), "conv-a", "op-legacy", 1, json.RawMessage(`{"outcome":""}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	outcome, at, found, err := files.FindOperationOutcome(context.Background(), "op-legacy")
	if err != nil || found || outcome != "" || !at.IsZero() {
		t.Fatalf("outcome=%q at=%v found=%v err=%v; want unknown", outcome, at, found, err)
	}
}

func appendLaterResult(t *testing.T, root, conversationID, operationID, outcome string) {
	t.Helper()
	path := filepath.Join(root, transcriptFileName(conversationID))
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(contents), []byte{'\n'})
	var line transcriptFileLine
	if err := json.Unmarshal(lines[len(lines)-1], &line); err != nil {
		t.Fatal(err)
	}
	if line.OperationID != operationID || line.Kind != "result" {
		t.Fatalf("last transcript line is not result for %s", operationID)
	}
	line.EntryID += "-later"
	line.At = line.At.Add(time.Second)
	line.Result = json.RawMessage(`{"outcome":"` + outcome + `"}`)
	encoded, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	if len(contents) > 0 && contents[len(contents)-1] != '\n' {
		contents = append(contents, '\n')
	}
	contents = append(contents, encoded...)
	contents = append(contents, '\n')
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
}
