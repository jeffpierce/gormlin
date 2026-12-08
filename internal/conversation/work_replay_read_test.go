package conversation

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

func TestWorkReplayIndexedReadFollowsMovedPlacement(t *testing.T) {
	ctx := context.Background()
	s, files, command, accepted, origin := workReplayFixture(t)
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.AppendWorkAdmission(ctx, "conv", "operation", 1, raw, origin, command); err != nil {
		t.Fatal(err)
	}
	if err = files.moveToArchive("conv"); err != nil {
		t.Fatal(err)
	}
	got, err := s.readRetainedWorkAdmission(ctx, "conv", "origin", "cmd", 1)
	if err != nil || !got.Found || got.Accepted.OperationID != "operation" || got.Origin.Work.InvocationID != "invocation" {
		t.Fatalf("moved transcript read = %+v, %v", got, err)
	}
	t.Log("strict indexed replay followed the transcript into its archived placement")
}

func TestWorkReplayIndexedReadRefusesTornTail(t *testing.T) {
	ctx := context.Background()
	s, files, command, accepted, origin := workReplayFixture(t)
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.AppendWorkAdmission(ctx, "conv", "operation", 1, raw, origin, command); err != nil {
		t.Fatal(err)
	}
	path, _, err := files.path("conv")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"kind":"admission"`); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = s.readRetainedWorkAdmission(ctx, "conv", "origin", "cmd", 1)
	if sidecarCause(err) != transcriptIndexTailIncomplete {
		t.Fatalf("torn strict read cause = %v, want %s", err, transcriptIndexTailIncomplete)
	}
	t.Log("strict indexed replay refused the torn tail with transcript_tail_incomplete")
}
