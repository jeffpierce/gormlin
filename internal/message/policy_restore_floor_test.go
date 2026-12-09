package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type policyRestoreFloorStore struct {
	*fakeStore
	newestFloor int
	byFloor     map[int]seam.Transcript
	whole       seam.Transcript
	readFloors  []int
	wholeReads  int
}

func (s *policyRestoreFloorStore) ReadConversationCoordinate(_ context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	s.fakeStore.mu.Lock()
	defer s.fakeStore.mu.Unlock()
	c := s.fakeStore.conversations[id]
	return seam.ConversationCoordinate{ConversationID: c.ConversationID, StandingAgentID: c.StandingAgentID,
		HeadID: c.HeadID, Generation: c.Generation}, nil
}

func (s *policyRestoreFloorStore) ReadContextCheckpointProjection(_ context.Context, c seam.ConversationCoordinate) (*seam.ContextCheckpoint, error) {
	if s.newestFloor == 0 {
		return nil, nil
	}
	return &seam.ContextCheckpoint{ID: "new-summary", ConversationID: c.ConversationID,
		CoveredGeneration: s.newestFloor, Method: seam.ContextSummaryMethod, Summary: "new summary"}, nil
}

func (s *policyRestoreFloorStore) LoadTranscriptAfter(_ context.Context, _ seam.OpaqueID, floor int) (seam.Transcript, error) {
	s.readFloors = append(s.readFloors, floor)
	transcript, ok := s.byFloor[floor]
	if !ok {
		return seam.Transcript{}, errors.New("unexpected history floor")
	}
	transcript.HistoryFloor = floor
	return transcript, nil
}

func (s *policyRestoreFloorStore) LoadTranscript(_ context.Context, _ seam.OpaqueID) (seam.Transcript, error) {
	s.wholeReads++
	return s.whole, nil
}

func policyRestoreEntry(generation int, id string) seam.TranscriptEntry {
	return seam.TranscriptEntry{ConversationGeneration: generation, MessageID: seam.OpaqueID(id),
		Input: seam.TextContent("input " + id), Outcome: seam.OutcomeCompleted}
}

func policyRestoreFloorFixture(t *testing.T, floor, newestFloor int) (*Authority, *dispatchJob, *policyRestoreFloorStore, *bytes.Buffer, policyCheckpointState) {
	t.Helper()
	conversation := seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 12, StandingAgentID: seam.StandingAgentID}
	accepted := seam.Transcript{Conversation: conversation, Entries: []seam.TranscriptEntry{policyRestoreEntry(3, "accepted-3"), policyRestoreEntry(4, "accepted-4")}, HistoryFloor: floor}
	newer := seam.Transcript{Conversation: conversation, Entries: []seam.TranscriptEntry{policyRestoreEntry(8, "newer-8"), policyRestoreEntry(12, "newer-12")}}
	store := &policyRestoreFloorStore{fakeStore: newFakeStore(), newestFloor: newestFloor,
		byFloor: map[int]seam.Transcript{floor: accepted, newestFloor: newer}, whole: accepted}
	store.seed(conversation)
	resolver := &fakeResolver{ref: "cred"}
	a := newTestAuthority(t, store.fakeStore, &fakeAdapter{}, resolver, nil)
	a.store = store
	var logs bytes.Buffer
	a.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cmd := newTestCommand(conversation.ConversationID, conversation.HeadID, conversation.Generation)
	op := &opState{operationID: "restore-operation", traceID: "restore-trace", configRevision: seam.ConfigRevisionString("test-revision-1"),
		requestSettings: &seam.ModelRequestSettings{MaxTokens: 1024}}
	job := &dispatchJob{op: op, cmd: cmd, binding: testBinding(), policyAccepted: &seam.Accepted{}}
	job.provider.resolver = resolver
	canonical := seam.DispatchRequest{Command: cmd, History: accepted, Binding: testBinding(),
		RequestSettings: op.requestSettings, MaxTokens: 1024}
	state := policyCheckpointState{Canonical: capturePolicyRequest(canonical), Pending: capturePolicyRequest(canonical)}
	return a, job, store, &logs, state
}

func TestPolicyRestoreUsesParkedHistoryFloorAfterNewSummary(t *testing.T) {
	const parkedFloor, newerFloor = 3, 8
	a, job, store, _, state := policyRestoreFloorFixture(t, parkedFloor, newerFloor)
	if _, err := a.reconstructPolicyRequest(context.Background(), job, state); err != nil {
		t.Fatalf("restore did not proceed from the parked history: %v", err)
	}
	if len(store.readFloors) != 1 || store.readFloors[0] != parkedFloor {
		t.Fatalf("history floors read = %v, want parked floor %d (newest is %d)", store.readFloors, parkedFloor, newerFloor)
	}
}

func TestPolicyRestoreFloorZeroReadsWholeTranscript(t *testing.T) {
	a, job, store, _, state := policyRestoreFloorFixture(t, 0, 8)
	if _, err := a.reconstructPolicyRequest(context.Background(), job, state); err != nil {
		t.Fatalf("whole-transcript restore did not proceed: %v", err)
	}
	if store.wholeReads != 1 || len(store.readFloors) != 0 {
		t.Fatalf("whole reads=%d floor reads=%v, want one whole read", store.wholeReads, store.readFloors)
	}
}

func TestPolicyRestoreHistoryMismatchIsTypedAndLogged(t *testing.T) {
	a, job, _, logs, state := policyRestoreFloorFixture(t, 3, 8)
	state.Canonical.History.Entries = append([]seam.TranscriptEntry(nil), state.Canonical.History.Entries...)
	state.Canonical.History.Entries[0].MessageID = "different-accepted-entry"
	_, err := a.reconstructPolicyRequest(context.Background(), job, state)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "policy_restore_history_mismatch" {
		t.Fatalf("mismatch error = %v, want typed policy_restore_history_mismatch", err)
	}
	if !strings.Contains(logs.String(), "message: policy restore history rejected") || !strings.Contains(logs.String(), "floor_generation=3") || !strings.Contains(logs.String(), "newest_floor_generation=8") {
		t.Fatalf("mismatch receipt omitted decision/floors: %s", logs.String())
	}
}

func TestPolicyRestoreOldCanonicalWithoutStoppedTurnStillRefuses(t *testing.T) {
	a, job, store, _, state := policyRestoreFloorFixture(t, 3, 8)
	stopped := policyRestoreEntry(3, "stopped")
	stopped.Outcome, stopped.PartialCommitted = seam.OutcomeCancelled, true
	store.byFloor[3] = seam.Transcript{Conversation: state.Canonical.History.Conversation, Entries: []seam.TranscriptEntry{stopped}}
	state.Canonical.History.Entries = nil // old-build park dropped this stopped turn
	state.Pending.History.Entries = nil
	_, err := a.reconstructPolicyRequest(context.Background(), job, state)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "policy_restore_history_mismatch" {
		t.Fatalf("old canonical error = %v, want typed policy_restore_history_mismatch", err)
	}
}
