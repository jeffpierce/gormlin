package conversation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The local transcript survives reopening, while the in-process journal can
// also contain the same admission. Neither source proves legacy completeness.
// Without a start marker the goal's place is the head it was created on: an
// admission accepted on an earlier head is left out and one accepted on that
// head is counted, even when the clock was set back an hour before it.
func TestGoalAcceptedWorkReadsDurableAdmissions(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coordinate, err := createRootWithTitleSource(ctx, "goal-agent", "Goal", "manual")
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC()
	prior, current := seam.NewOpaqueID(), seam.NewOpaqueID()
	appendAdmission := func(id seam.OpaqueID, generation int64, at time.Time) {
		accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: id, CreatedAt: at}, ConversationID: coordinate.ConversationID}
		raw, marshalErr := json.Marshal(accepted)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if _, appendErr := s.transcriptFiles.AppendAdmission(ctx, string(coordinate.ConversationID), string(id), generation, raw, seam.AcceptedOrigin{Kind: "local-gui"}); appendErr != nil {
			t.Fatal(appendErr)
		}
	}
	appendAdmission(prior, 0, created.Add(-time.Minute))
	// The prior turn committed, so the goal was created on the next head.
	goalHead := commitCoverageTurn(t, s.transcriptFiles, coordinate, prior)
	appendAdmission(current, int64(goalHead.Generation), created.Add(-time.Hour))
	query := seam.GoalAcceptedWorkQuery{GoalID: "goal",
		Target: seam.GoalTarget{StandingAgentID: coordinate.StandingAgentID, Original: goalHead, Current: goalHead, ChainState: "original"}}
	// A new file reader has no open transcript cache, as after process restart.
	fresh, err := NewTranscriptFiles(filepath.Join(root, "transcripts"))
	if err != nil {
		t.Fatal(err)
	}
	s.transcriptFiles = fresh
	read := func() seam.GoalAcceptedWorkHistory {
		t.Helper()
		got, readErr := s.ReadGoalAcceptedWork(ctx, query)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return got
	}
	got := read()
	if got.Complete || got.AcceptedOperationCount != 1 || got.Reason == "" {
		t.Fatalf("reopened coverage = %+v", got)
	}
	for _, intent := range []dispatchIntent{{OperationID: string(current), ExpectedGeneration: 1}, {OperationID: string(prior), ExpectedGeneration: 0}} {
		intent.ConversationID = string(coordinate.ConversationID)
		if err = admitDispatchIntent(intent); err != nil {
			t.Fatal(err)
		}
		id := intent.OperationID
		t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, id); journal.mu.Unlock() })
	}
	got = read()
	if got.Complete || got.AcceptedOperationCount != 1 {
		t.Fatalf("deduplicated coverage = %+v", got)
	}
	path, _, err := fresh.path(string(coordinate.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"unfinished":`); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	got = read()
	if got.Complete || got.Reason != "durable conversation admission history could not be read completely" {
		t.Fatalf("torn coverage = %+v", got)
	}
}

// commitCoverageTurn commits one turn of operation on coordinate and returns the new head.
func commitCoverageTurn(t *testing.T, files *TranscriptFiles, coordinate seam.ConversationCoordinate, operation seam.OpaqueID) seam.ConversationCoordinate {
	t.Helper()
	id, command, message := string(coordinate.ConversationID), seam.NewOpaqueID(), seam.NewOpaqueID()
	content, _ := encodeContent(&seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hello"}}})
	response := seam.TextContent("hello")
	result, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: operation, Causal: seam.Causal{CommandID: command}}, ConversationID: coordinate.ConversationID,
		MessageID: message, StandingAgentID: coordinate.StandingAgentID, Outcome: seam.OutcomeCompleted, ReceiptID: "receipt", Response: &response})
	req := CommitRequest{ConversationID: id, OperationID: string(operation), CommandID: string(command), UserMessage: Message{MessageID: string(message), Content: content},
		AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: content}, Result: result, ReceiptID: "receipt", TranscriptFiles: files}
	if _, err := commitPairCore(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	head, err := transcriptHead(context.Background(), files, id)
	if err != nil || head.Generation != 1 {
		t.Fatalf("committed head %+v %v", head, err)
	}
	return seam.ConversationCoordinate{ConversationID: coordinate.ConversationID, StandingAgentID: coordinate.StandingAgentID, HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation)}
}

func TestGoalAcceptedWorkMarkerSurvivesReopenAndClockRollback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	conversations := NewStore(h, nil)
	if err = conversations.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coordinate, err := createRootWithTitleSource(ctx, "coverage-agent", "Goal", "manual")
	if err != nil {
		t.Fatal(err)
	}
	goalStore := goals.NewStore(h, nil, nil)
	goalStore.SetAcceptedWorkStarter(conversations)
	spec := seam.GoalSpec{Objective: "test", Target: seam.GoalTarget{StandingAgentID: coordinate.StandingAgentID, Original: coordinate}}
	receipt, err := goalStore.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "goal-create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p"})
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := goalStore.ReadGoalWorkEvidence(ctx, "p", receipt.GoalID)
	if err != nil || evidence.AcceptedWorkStart == "" {
		t.Fatalf("missing saved marker: %+v %v", evidence, err)
	}
	query := seam.GoalAcceptedWorkQuery{GoalID: receipt.GoalID, StartToken: evidence.AcceptedWorkStart,
		Target: seam.GoalTarget{StandingAgentID: coordinate.StandingAgentID, Original: coordinate, Current: coordinate, ChainState: "original"}}
	read := func() seam.GoalAcceptedWorkHistory {
		t.Helper()
		out, readErr := conversations.ReadGoalAcceptedWork(ctx, query)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return out
	}
	if got := read(); !got.Complete || got.AcceptedOperationCount != 0 {
		t.Fatalf("new goal coverage = %+v", got)
	}
	operation := seam.NewOpaqueID()
	// Its wall clock is earlier than goal creation, but its append position is after the marker.
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: operation, CreatedAt: evidence.CreatedAt.Add(-time.Hour)}, ConversationID: coordinate.ConversationID}
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conversations.transcriptFiles.AppendAdmission(ctx, string(coordinate.ConversationID), string(operation), 0, raw, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	fresh, err := NewTranscriptFiles(filepath.Join(root, "transcripts"))
	if err != nil {
		t.Fatal(err)
	}
	conversations.transcriptFiles = fresh
	goalStore = goals.NewStore(h, nil, nil)
	reopened, err := goalStore.ReadGoalWorkEvidence(ctx, "p", receipt.GoalID)
	if err != nil || reopened.AcceptedWorkStart != query.StartToken {
		t.Fatalf("goal marker after reopen = %+v %v", reopened, err)
	}
	if got := read(); !got.Complete || got.AcceptedOperationCount != 1 {
		t.Fatalf("reopened coverage = %+v", got)
	}
	// A committed successor is rebuilt from its retained rollover fact. Its
	// root proves admissions from the beginning of that conversation.
	successor := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: coordinate.StandingAgentID, HeadID: seam.NewOpaqueID()}
	at := time.Now().UTC()
	rollover := seam.ContextRollover{CommandID: seam.NewOpaqueID(), Phase: "committed", CreatedAt: at, UpdatedAt: at, Predecessor: coordinate, Successor: &successor}
	fact := rolloverFact{View: rollover, Title: "continued", TitleSource: "manual"}
	if err = fresh.AppendFact(ctx, string(successor.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	if _, err = conversations.completeRolloverSuccessor(ctx, fresh, fact); err != nil {
		t.Fatal(err)
	}
	if err = conversations.rebuildCommittedRollovers(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	successorOp := seam.NewOpaqueID()
	accepted = seam.Accepted{Envelope: seam.Envelope{OperationID: successorOp, CreatedAt: evidence.CreatedAt.Add(-2 * time.Hour)}, ConversationID: successor.ConversationID}
	raw, err = json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fresh.AppendAdmission(ctx, string(successor.ConversationID), string(successorOp), 0, raw, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	query.Target.Current, query.Target.ChainState = successor, "committed_successors"
	query.Target.SuccessorLinks = []seam.GoalTargetSuccessor{{RolloverCommandID: rollover.CommandID, Predecessor: coordinate, Successor: successor, CommittedAt: at}}
	if got := read(); !got.Complete || got.AcceptedOperationCount != 2 {
		t.Fatalf("successor coverage = %+v", got)
	}
	query.StartToken = "wrong-token"
	if got := read(); got.Complete {
		t.Fatalf("unknown marker claimed complete: %+v", got)
	}
}

func TestGoalAcceptedWorkMarkerRetainsOverlappingAdmission(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coordinate, err := createRootWithTitleSource(ctx, "overlap-agent", "Goal", "manual")
	if err != nil {
		t.Fatal(err)
	}
	op := seam.NewOpaqueID()
	if err = admitDispatchIntent(dispatchIntent{OperationID: string(op), ConversationID: string(coordinate.ConversationID), Active: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, string(op)); journal.mu.Unlock() })
	var token seam.OpaqueID
	if err = s.WithGoalAcceptedWorkStart(ctx, "overlap-goal", coordinate, func(value seam.OpaqueID) error { token = value; return nil }); err != nil || token == "" {
		t.Fatalf("start marker = %q, %v", token, err)
	}
	// The process-local journal disappears on restart, but overlap remains.
	journal.mu.Lock()
	delete(journal.intents, string(op))
	journal.mu.Unlock()
	query := seam.GoalAcceptedWorkQuery{GoalID: "overlap-goal", StartToken: token,
		Target: seam.GoalTarget{StandingAgentID: coordinate.StandingAgentID, Original: coordinate, Current: coordinate, ChainState: "original"}}
	got, err := s.ReadGoalAcceptedWork(ctx, query)
	if err != nil || !got.Complete || got.AcceptedOperationCount != 1 {
		t.Fatalf("overlapping work = %+v, %v", got, err)
	}
}
