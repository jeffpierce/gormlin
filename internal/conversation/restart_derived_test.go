package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A committed rollover and a failed turn live only in the transcript files
// after a restart: with the in-process books empty they must come back.
func TestRolloverAndFailedTurnComeBackFromTranscriptFiles(t *testing.T) {
	ctx := context.Background()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	successor, predecessor, now := string(seam.NewOpaqueID()), string(seam.NewOpaqueID()), time.Now().UTC()
	view := seam.ContextRollover{CommandID: "cmd-1", Phase: "committed", Bootstrap: "handoff text", CreatedAt: now,
		Predecessor: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(predecessor)},
		Successor:   &seam.ConversationCoordinate{ConversationID: seam.OpaqueID(successor)}}
	if err = files.AppendFact(ctx, successor, factRollover, rolloverFact{View: view}); err != nil {
		t.Fatal(err)
	}
	savedR, savedO, savedB := hub.rollovers, hub.rolloverOrder, hub.bootstraps
	t.Cleanup(func() { hub.rollovers, hub.rolloverOrder, hub.bootstraps = savedR, savedO, savedB })
	hub.rollovers, hub.rolloverOrder, hub.bootstraps = map[seam.OpaqueID]*rolloverRecord{}, nil, map[seam.OpaqueID]rolloverBootstrap{}
	s := &Store{log: slog.Default()}
	if err = s.rebuildCommittedRollovers(ctx, files); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ReadContextBootstrap(ctx, seam.OpaqueID(successor)); got != "handoff text" {
		t.Fatalf("bootstrap after restart = %q", got)
	}
	if got, _ := s.ReadContextSuccessor(ctx, seam.OpaqueID(predecessor)); got.Successor == nil || got.Successor.ConversationID != seam.OpaqueID(successor) {
		t.Fatalf("successor after restart = %+v", got)
	}

	op := seam.NewOpaqueID()
	raw, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: op}, ConversationID: seam.OpaqueID(predecessor), Outcome: seam.OutcomeFailed})
	if _, err = files.AppendResult(ctx, predecessor, string(op), 1, "digest", raw, nil, nil); err != nil {
		t.Fatal(err)
	}
	frames, err := unpairedResultFrames(ctx, files, seam.OpaqueID(predecessor), nil)
	if err != nil || len(frames) != 1 || frames[0].OperationID != op || frames[0].EventKey != "result" {
		t.Fatalf("failed turn after restart = %+v err=%v", frames, err)
	}
}
