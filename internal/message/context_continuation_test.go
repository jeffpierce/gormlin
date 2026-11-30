package message

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// continuationStore is the message store double for the controlled-compaction
// continuation: the conversation table, the queued-input read the host uses to
// decide, and the conversation's own model choice and effort.
type continuationStore struct {
	*fakeStore
	mu      sync.Mutex
	pending []seam.InboxItem
	choice  seam.ConversationModelChoice
}

func (s *continuationStore) ListPendingInboxForConversation(context.Context, seam.OpaqueID, seam.OpaqueID) ([]seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seam.InboxItem(nil), s.pending...), nil
}

func (s *continuationStore) ReadConversationModelChoice(context.Context, seam.SurfaceEndpoint, seam.OpaqueID, *seam.RouteModelIntent) (seam.ConversationModelChoice, error) {
	return s.choice, nil
}

func (s *continuationStore) SetConversationModelChoice(context.Context, seam.SetConversationModelChoiceCommand) (seam.ConversationModelChoice, error) {
	return seam.ConversationModelChoice{}, nil
}

func (s *continuationStore) ReadConversationEffortOverride(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (string, error) {
	return "", nil
}

func (s *continuationStore) SetConversationModelEffort(context.Context, seam.SetConversationModelEffortCommand) (seam.ConversationModelChoice, error) {
	return seam.ConversationModelChoice{}, nil
}

func (s *continuationStore) queue(items ...seam.InboxItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = items
}

// continuationJournal records every admission the host made, so a test can
// count the turns one compaction started and read what each turn carried.
type continuationJournal struct {
	*boundedFrameJournal
	mu         sync.Mutex
	admissions []continuationAdmission
}

type continuationAdmission struct {
	command    seam.SendCommand
	provenance *seam.TranscriptProvenance
}

func (j *continuationJournal) BeginDispatch(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	j.mu.Lock()
	j.admissions = append(j.admissions, continuationAdmission{command: cmd, provenance: accepted.Provenance})
	j.mu.Unlock()
	return j.boundedFrameJournal.BeginDispatch(ctx, cmd, accepted)
}

func (j *continuationJournal) admitted() []continuationAdmission {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]continuationAdmission(nil), j.admissions...)
}

// continuationLog keeps the host's own receipts so a test can read the
// decision the host made and the operation it named.
type continuationLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *continuationLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *continuationLog) records() []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(l.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		rows = append(rows, row)
	}
	return rows
}

func (l *continuationLog) find(message string) (map[string]any, bool) {
	for _, row := range l.records() {
		if row["msg"] == message {
			return row, true
		}
	}
	return nil, false
}

func (l *continuationLog) count(message string) int {
	count := 0
	for _, row := range l.records() {
		if row["msg"] == message {
			count++
		}
	}
	return count
}

type continuationRig struct {
	authority *Authority
	journal   *continuationJournal
	adapter   *fakeAdapter
	logs      *continuationLog
	store     *continuationStore
	op        *opState
	result    seam.ContextRollover
}

func newContinuationRig(t *testing.T) *continuationRig {
	t.Helper()
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := &continuationStore{fakeStore: newFakeStore()}
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	journal := &continuationJournal{boundedFrameJournal: &boundedFrameJournal{}}
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted,
			MessageID: req.Command.MessageID, Terminal: true}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	logs := &continuationLog{}
	done := make(chan seam.OpaqueID, 1)
	authority := New(Config{
		Adapters:       map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter},
		Resolvers:      map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "credential"}},
		Catalog:        Catalog{testBindingID: testBinding()},
		Store:          store,
		Journal:        journal,
		Classifier:     fakeClassifier{},
		ConfigRevision: seam.ConfigRevisionString("test-revision-1"),
		OnTerminal:     func(id seam.OpaqueID) { done <- id },
		Logger:         slog.New(slog.NewJSONHandler(logs, nil)),
	})
	t.Cleanup(authority.Close)
	return &continuationRig{
		authority: authority, journal: journal, adapter: adapter, logs: logs, store: store,
		op: &opState{operationID: seam.NewOpaqueID(), traceID: seam.NewOpaqueID(), conversationID: conversationID,
			standingAgentID: seam.StandingAgentID, binding: testBinding(), configRevision: seam.ConfigRevisionString("test-revision-1")},
		result: seam.ContextRollover{CommandID: "command-1", Phase: "committed", Trigger: "keyframe-prompted",
			Predecessor:  seam.ConversationCoordinate{ConversationID: conversationID, HeadID: headID, Generation: 1},
			Endpoint:     seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"},
			AttachmentID: "attachment", AttachmentRevision: 1},
	}
}

// The agent asked for the compaction; the chat was idle; the host now gives
// the agent the turn it asked for, with the host's own text as the input.
func TestControlledCompactionContinuationStartsHostTurn(t *testing.T) {
	rig := newContinuationRig(t)
	rig.authority.continueAfterControlledCompaction(context.Background(), rig.op, seam.OutcomeCompleted, rig.result)
	admitted := rig.journal.admitted()
	if len(admitted) != 1 {
		t.Fatalf("continuation admitted %d turns, want 1", len(admitted))
	}
	command := admitted[0].command
	if len(command.Input.Blocks) != 1 || command.Input.Blocks[0].Text != compactionContinuationText {
		t.Fatalf("continuation input is not the host text: %+v", command.Input)
	}
	if command.ConversationID != rig.result.Predecessor.ConversationID || command.StandingAgentID != seam.StandingAgentID {
		t.Fatalf("continuation left the conversation: %+v", command)
	}
	// Host-authored: the transcript shows the host's text, not the operator's.
	if admitted[0].provenance == nil || admitted[0].provenance.Kind != seam.TranscriptSourceAutomated {
		t.Fatalf("continuation is not host-authored: %+v", admitted[0].provenance)
	}
	record, ok := rig.logs.find("message: controlled compaction continuation decided")
	if !ok {
		t.Fatal("no continuation receipt was logged")
	}
	if record["decision"] != compactionContinued || record["command_id"] != "command-1" {
		t.Fatalf("continuation receipt is wrong: %+v", record)
	}
	if operation, _ := record["operation_id"].(string); operation == "" {
		t.Fatalf("continuation receipt names no operation: %+v", record)
	}
}

// Queued input already gives this chat its turn: the host starts no second one.
func TestControlledCompactionContinuationWaitsForQueuedInput(t *testing.T) {
	rig := newContinuationRig(t)
	rig.store.queue(seam.InboxItem{ItemID: "item-1", ConversationID: rig.result.Predecessor.ConversationID,
		Origin: seam.InboxOriginOperator, State: seam.InboxStatePending})
	rig.authority.continueAfterControlledCompaction(context.Background(), rig.op, seam.OutcomeCompleted, rig.result)
	if admitted := rig.journal.admitted(); len(admitted) != 0 {
		t.Fatalf("continuation started %d turns beside queued input", len(admitted))
	}
	record, ok := rig.logs.find("message: controlled compaction continuation decided")
	if !ok {
		t.Fatal("no continuation receipt was logged")
	}
	if record["decision"] != compactionInboxPending {
		t.Fatalf("continuation receipt is wrong: %+v", record)
	}
}

// The operator's /compact keeps the next turn to the operator.
func TestControlledCompactionOperatorSlashStartsNothing(t *testing.T) {
	rig := newContinuationRig(t)
	rig.result.Trigger = "slash"
	rig.authority.continueAfterControlledCompaction(context.Background(), rig.op, seam.OutcomeCompleted, rig.result)
	if admitted := rig.journal.admitted(); len(admitted) != 0 {
		t.Fatalf("the operator's /compact started %d turns", len(admitted))
	}
	record, ok := rig.logs.find("message: controlled compaction continuation decided")
	if !ok {
		t.Fatal("no continuation receipt was logged")
	}
	if record["decision"] != compactionOperatorSlash {
		t.Fatalf("continuation receipt is wrong: %+v", record)
	}
}

// A recovery pass that finishes the same compaction command again starts no
// second continuation turn: the chat gets one turn, not two.
func TestControlledCompactionContinuationSurvivesRecoveryPass(t *testing.T) {
	rig := newContinuationRig(t)
	rig.op.contextRolloverID = rig.result.CommandID
	rig.op.contextCompactionTrigger = "keyframe-prompted"
	rig.authority.finishContextRollover = func(context.Context, seam.OpaqueID) ([]seam.ContextRollover, error) {
		return []seam.ContextRollover{rig.result}, nil
	}
	rig.authority.finishControlledContext(rig.op, seam.OutcomeCompleted)
	rig.authority.finishControlledContext(rig.op, seam.OutcomeCompleted)
	admitted := rig.journal.admitted()
	if len(admitted) != 1 {
		t.Fatalf("a recovery pass started %d continuation turns for one command, want 1", len(admitted))
	}
	if count := rig.logs.count("message: controlled compaction continuation decided"); count != 2 {
		t.Fatalf("expected one receipt per decision, got %d", count)
	}
}

// One compaction command gets one continuation turn: a later pass that
// finishes the same command again starts nothing.
func TestControlledCompactionContinuationRunsOncePerCommand(t *testing.T) {
	rig := newContinuationRig(t)
	rig.authority.continueAfterControlledCompaction(context.Background(), rig.op, seam.OutcomeCompleted, rig.result)
	rig.authority.continueAfterControlledCompaction(context.Background(), rig.op, seam.OutcomeCompleted, rig.result)
	admitted := rig.journal.admitted()
	if len(admitted) != 1 {
		t.Fatalf("one command started %d continuation turns, want 1", len(admitted))
	}
	if count := rig.logs.count("message: controlled compaction continuation decided"); count != 2 {
		t.Fatalf("expected one receipt per decision, got %d", count)
	}
}
