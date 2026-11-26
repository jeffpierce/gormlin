package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSendContinuesWhenHistoricalGoalControlReadFails(t *testing.T) {
	broken := newTestCommand("broken-replay-chat", "broken-head", 1)
	sibling := newTestCommand("healthy-replay-chat", "healthy-head", 1)
	store := &goalReplayTestStore{fakeStore: newFakeStore()}
	for _, cmd := range []seam.SendCommand{broken, sibling} {
		store.seed(seam.Conversation{ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID,
			Generation: cmd.ExpectedConversationGeneration, StandingAgentID: cmd.StandingAgentID})
	}
	reader := &goalReplayTestReader{started: make(chan struct{}), release: make(chan struct{}), brokenOperation: goalReplayPriorOperation(broken.ConversationID)}
	calls := make(chan seam.DispatchRequest, 2)
	done := make(chan seam.OpaqueID, 2)
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		calls <- req
		err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted,
			MessageID: req.Command.MessageID, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, err
	}}
	var output bytes.Buffer
	a := New(Config{Store: store, Classifier: fakeClassifier{}, GoalContinuations: reader,
		ConfigRevision: seam.ConfigRevisionInt(1), Catalog: Catalog{testBindingID: testBinding()},
		Adapters:   map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter},
		Resolvers:  map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "goal-replay-test"}},
		Logger:     slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelWarn})),
		OnTerminal: func(id seam.OpaqueID) { done <- id }})
	t.Cleanup(a.Close)

	brokenSink := &fakeSink{}
	brokenAccepted, err := a.Send(context.Background(), broken, brokenSink)
	if err != nil || brokenAccepted.State != seam.AcceptanceAccepted {
		t.Fatalf("broken replay send: state=%s err=%v", brokenAccepted.State, err)
	}
	select {
	case <-reader.started:
	case <-time.After(5 * time.Second):
		t.Fatal("dispatch never attempted the historical control read")
	}
	siblingSink := &fakeSink{}
	siblingAccepted, err := a.Send(context.Background(), sibling, siblingSink)
	if err != nil || siblingAccepted.State != seam.AcceptanceAccepted {
		t.Fatalf("sibling send: state=%s err=%v", siblingAccepted.State, err)
	}
	assertGoalReplayDispatch(t, done, calls, siblingAccepted, siblingSink, true)

	close(reader.release)
	assertGoalReplayDispatch(t, done, calls, brokenAccepted, brokenSink, false)
	a.Close() // Join dispatch before consuming the captured log.

	records := json.NewDecoder(&output)
	warnings := 0
	for records.More() {
		var record map[string]any
		if err := records.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record["msg"] != "message: goal control history unavailable" {
			continue
		}
		warnings++
		cause, _ := record["cause"].(string)
		if record["level"] != "WARN" || record["module"] != "message" ||
			record["operation_id"] != string(brokenAccepted.OperationID) || record["conversation_id"] != string(broken.ConversationID) ||
			record["decision_point"] != "goal_control_history" || record["effect"] != "goal control events not replayed into this turn" ||
			!strings.Contains(cause, "historical goal index unreadable") {
			t.Fatalf("unexpected replay warning: %+v", record)
		}
	}
	if warnings != 1 {
		t.Fatalf("got %d replay warnings, want one", warnings)
	}
}

func TestParkedSummaryRetainsWhetherHistoricalGoalControlsWereOmitted(t *testing.T) {
	for _, historical := range []bool{false, true} {
		outer := seam.DispatchRequest{HostGoalControlHistory: map[seam.OpaqueID][]seam.GoalControlEvent{"prior": nil}}
		if historical {
			outer.HostGoalControlHistory["prior"] = []seam.GoalControlEvent{{Kind: seam.GoalControlResumed, GoalID: "goal"}}
		}
		job := &dispatchJob{op: &opState{operationID: "operation"},
			policyOuterRequest: &outer, policySummary: &policySummaryCursor{PendingRequestDigest: "pending"}}
		job.policyStream = newSequencedSink(&fakeSink{}, seam.ConfigRevisionInt(1), job.op, job.cmd, "stream")
		summary := seam.DispatchRequest{Purpose: "context_compaction"}
		checkpoint, err := (&Authority{}).preparePolicyPark(job, "attempt", summary, summary)
		if err != nil {
			t.Fatal(err)
		}
		var state policyCheckpointState
		if err := json.Unmarshal(checkpoint.Checkpoint.State, &state); err != nil {
			t.Fatal(err)
		}
		if state.Summary == nil || state.Summary.WithoutGoalControlHistory == historical {
			t.Fatalf("historical controls present = %v, retained cursor = %+v", historical, state.Summary)
		}
	}
}

func assertGoalReplayDispatch(t *testing.T, done <-chan seam.OpaqueID, calls <-chan seam.DispatchRequest,
	accepted seam.Accepted, sink *fakeSink, wantReplay bool) {
	t.Helper()
	select {
	case id := <-done:
		if id != accepted.OperationID {
			t.Fatalf("completed operation %s, want %s", id, accepted.OperationID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("send did not settle")
	}
	select {
	case req := <-calls:
		if req.Command.OperationID != accepted.OperationID || len(req.History.Entries) != 1 ||
			(len(req.HostGoalControlHistory[goalReplayPriorOperation(accepted.ConversationID)]) == 1) != wantReplay {
			t.Fatalf("unexpected provider request: operation=%s history=%v goal history=%v",
				req.Command.OperationID, req.History.Entries, req.HostGoalControlHistory)
		}
	default:
		t.Fatal("send settled without reaching the provider")
	}
	_, _, results, failures := sink.snapshot()
	if len(results) != 1 || results[0].Outcome != seam.OutcomeCompleted || len(failures) != 0 {
		t.Fatalf("provider turn did not complete: results=%v failures=%v", results, failures)
	}
}

func goalReplayPriorOperation(conversationID seam.OpaqueID) seam.OpaqueID {
	return "prior-" + conversationID
}

type goalReplayTestStore struct{ *fakeStore }

func (s *goalReplayTestStore) LoadTranscript(ctx context.Context, conversationID seam.OpaqueID) (seam.Transcript, error) {
	history, err := s.fakeStore.LoadTranscript(ctx, conversationID)
	if err == nil {
		response := seam.TextContent("Earlier reply")
		history.Entries = []seam.TranscriptEntry{{OperationID: goalReplayPriorOperation(conversationID), Outcome: seam.OutcomeCompleted,
			Input: seam.TextContent("Earlier message"), Response: &response}}
	}
	return history, err
}

type goalReplayTestReader struct {
	seam.GoalContinuationAuthority
	seam.GoalControlEventAuthority
	started, release chan struct{}
	brokenOperation  seam.OpaqueID
}

func (r *goalReplayTestReader) GoalControlEventsForOperations(ctx context.Context, ids []seam.OpaqueID) (map[seam.OpaqueID][]seam.GoalControlEvent, error) {
	if len(ids) != 1 {
		return nil, errors.New("test expected one prior operation")
	}
	if ids[0] == r.brokenOperation {
		close(r.started)
		select {
		case <-r.release:
			return nil, errors.New("historical goal index unreadable")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return map[seam.OpaqueID][]seam.GoalControlEvent{ids[0]: {{Kind: seam.GoalControlResumed, GoalID: "retained-goal"}}}, nil
}
