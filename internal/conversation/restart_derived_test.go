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
	parent := seam.ConversationCoordinate{ConversationID: seam.OpaqueID(predecessor), StandingAgentID: "agent", HeadID: seam.NewOpaqueID()}
	child := seam.ConversationCoordinate{ConversationID: seam.OpaqueID(successor), StandingAgentID: "agent", HeadID: seam.NewOpaqueID(), Generation: 1}
	view := seam.ContextRollover{CommandID: "cmd-1", Phase: "committed", Bootstrap: "handoff text", CreatedAt: now, UpdatedAt: now,
		Predecessor: parent, Successor: &child}
	if err = files.AppendFact(ctx, successor, factRollover, rolloverFact{View: view}); err != nil {
		t.Fatal(err)
	}
	for _, coord := range []seam.ConversationCoordinate{parent, child} {
		if err = files.AppendFact(ctx, string(coord.ConversationID), factRoot, ConversationRoot{StandingAgentID: "agent"}); err != nil {
			t.Fatal(err)
		}
		messageID := ""
		if coord.ConversationID == child.ConversationID {
			messageID, err = (&Store{log: slog.Default()}).writeRolloverHandoff(ctx, files, rolloverFact{View: view})
			if err != nil {
				t.Fatal(err)
			}
		}
		if err = files.AppendFact(ctx, string(coord.ConversationID), factHead, makeHead(string(coord.ConversationID), string(coord.HeadID), int64(coord.Generation), messageID, now)); err != nil {
			t.Fatal(err)
		}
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
	if _, err = files.AppendResult(ctx, predecessor, string(op), 1, raw, nil, nil); err != nil {
		t.Fatal(err)
	}
	frames, err := historyFixtureTerminalFrames(t, files, seam.OpaqueID(predecessor))
	if err != nil || len(frames) != 1 || frames[0].OperationID != op || frames[0].EventKey != "result" {
		t.Fatalf("failed turn after restart = %+v err=%v", frames, err)
	}

	// A failed turn keeps the operator's words on its result line.
	op2 := seam.NewOpaqueID()
	raw2, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: op2}, ConversationID: seam.OpaqueID(predecessor), Outcome: seam.OutcomeFailed})
	accepted := json.RawMessage(`{"state":"accepted","input":{"blocks":[{"type":"text","text":"hello again"}]}}`)
	if _, err = files.AppendAdmission(ctx, predecessor, string(op2), 2, accepted, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	if _, err = files.AppendResult(ctx, predecessor, string(op2), 2, raw2, nil, nil); err != nil {
		t.Fatal(err)
	}
	frames, err = historyFixtureTerminalFrames(t, files, seam.OpaqueID(predecessor))
	if err != nil || len(frames) != 3 || frames[1].EventKey != "accepted" || frames[1].OperationID != op2 || string(frames[1].Payload) != string(accepted) {
		t.Fatalf("failed turn input after restart = %+v err=%v", frames, err)
	}
}

// A rollover fact that landed without the successor's own facts is finished at
// boot, so the successor is a listed conversation with its lineage.
func TestRolloverSuccessorSettledAtBoot(t *testing.T) {
	ctx := context.Background()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	succ := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "agent-1", HeadID: seam.NewOpaqueID()}
	view := seam.ContextRollover{CommandID: "cmd-2", Phase: "committed", UpdatedAt: time.Now().UTC(),
		Predecessor: seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID()}, Successor: &succ}
	if err = files.AppendFact(ctx, string(succ.ConversationID), factRollover, rolloverFact{View: view, Title: "t (continued)", TitleSource: "derived"}); err != nil {
		t.Fatal(err)
	}
	(&Store{log: slog.Default()}).settleRolloverSuccessor(ctx, files, rolloverFact{View: view, Title: "t (continued)", TitleSource: "derived"})
	var meta ConversationMeta
	var root ConversationRoot
	if ok, _ := files.ReadFact(ctx, string(succ.ConversationID), factMeta, &meta); !ok || meta.Title != "t (continued)" {
		t.Fatalf("meta after boot = %+v", meta)
	}
	if ok, _ := files.ReadFact(ctx, string(succ.ConversationID), factRoot, &root); !ok || root.StandingAgentID != "agent-1" {
		t.Fatalf("root after boot = %+v", root)
	}
}
