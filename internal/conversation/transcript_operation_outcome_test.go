package conversation

import (
	"context"
	"testing"
)

// An operation from an earlier process has no dispatch intent; its outcome is
// the result line in the transcript file.
func TestFindOperationOutcomeFromResultLine(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = files.AppendResult(ctx, "conv-a", "op-1", 1, "digest", []byte(`{"outcome":"completed"}`), nil, nil, nil); err != nil {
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
