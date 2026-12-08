package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A restored summary park runs through the real restore loop (runPolicyRestore):
// a ready grant, the conversation store, a checkpoint store and a provider.
type discardParkStore struct {
	*fakeStore
	mu    sync.Mutex
	saved []seam.ContextCheckpoint
}

func (s *discardParkStore) ReadPolicyParkSignal(_ context.Context, operation, park seam.OpaqueID) (seam.PolicyParkSignal, error) {
	return seam.PolicyParkSignal{OperationID: operation, ParkID: park, State: "ready",
		Resume: &seam.PolicyParkResume{ParkID: park, RulingCommandID: "ruling"}}, nil
}

func (s *discardParkStore) LoadContextCheckpoint(context.Context, seam.ContextCheckpointTarget) (*seam.ContextCheckpoint, error) {
	return nil, nil
}

func (s *discardParkStore) SaveContextCheckpoint(_ context.Context, _ seam.ContextCheckpointTarget, c seam.ContextCheckpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved = append(s.saved, c)
	return nil
}

type discardRestore struct {
	a        *Authority
	job      *dispatchJob
	store    *discardParkStore
	sink     *fakeSink
	logs     bytes.Buffer
	state    policyCheckpointState     // as decodePolicyCheckpoint returned it
	park     seam.PolicyParkCheckpoint // as makePolicyParkPreparation wrote it
	pending  seam.DispatchRequest      // the parked summary chunk request
	requests []seam.DispatchRequest
	// terminal hears each operation the authority ends. The turn's end line is
	// written before it, so the logs are whole once an operation is heard here;
	// a result on the sink comes earlier, while the turn is still ending.
	terminal chan seam.OpaqueID
}

// newDiscardRestore parks the first summary chunk of a worker turn the way the
// live capture does, lets tamper corrupt the cursor, encodes and decodes the
// checkpoint as RestorePolicyPark does, and readies the restored job.
// failParked makes the provider fail the parked chunk request.
func newDiscardRestore(t *testing.T, tamper func(*policySummaryCursor), failParked bool) *discardRestore {
	t.Helper()
	f := &discardRestore{store: &discardParkStore{fakeStore: newFakeStore()}, sink: &fakeSink{}, terminal: make(chan seam.OpaqueID, 4)}
	f.store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	resolver := &fakeResolver{ref: "cred"}
	var mu sync.Mutex
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		mu.Lock()
		f.requests = append(f.requests, req)
		mu.Unlock()
		if req.Purpose == "context_compaction" {
			if failParked && f.isParked(req) {
				return seam.DispatchOutcome{}, errors.New("provider refused the parked chunk")
			}
			return briefReply(sink, steadyBrief(0))
		}
		err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, err
	}}
	f.a = newTestAuthority(t, f.store.fakeStore, adapter, resolver, func(op seam.OpaqueID) { f.terminal <- op })
	f.a.store, f.a.usageStore = f.store, &samplingUsage{}
	f.a.log = slog.New(slog.NewTextHandler(&f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cmd := newTestCommand("conversation", "head", 1)
	op := &opState{operationID: seam.NewOpaqueID(), traceID: "trace", configRevision: seam.ConfigRevisionString("test-revision-1"),
		requestSettings: &seam.ModelRequestSettings{MaxTokens: 1024}, dispatchStarted: true, parked: true, policyParkID: "park",
		forceContextSummary: true, generalSettings: seam.GeneralSettings{ContextCompaction: seam.DefaultContextCompactionSettings()}}
	job := &dispatchJob{op: op, cmd: cmd, binding: testBinding(), policyAccepted: &seam.Accepted{}, sink: f.sink, acceptedAt: time.Now()}
	job.provider = providerSnapshot{adapter: adapter, resolver: resolver, hasMetadata: true,
		metadata: seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "lane", IntendedClass: "api"}}
	work := strings.Repeat("worker progress note. ", 200)
	job.working = &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: cmd.Input},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent(work)},
	}}
	history, failure := f.a.loadDispatchHistory(context.Background(), &job.cmd, false, f.a.logWith(op.operationID, op.traceID))
	if failure != nil {
		t.Fatalf("history: %v", *failure)
	}
	outer := seam.DispatchRequest{Command: cmd, History: history, WorkingTurns: job.working, Binding: testBinding()}
	plan, err := contextplan.Prepare(outer, nil, 1, contextplan.SourceViewAttributed)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := contextplan.Project(outer, nil)
	if err != nil {
		t.Fatal(err)
	}
	budget := contextSummaryBudget{Window: 200000, ProviderWindow: 200000, PreparationWindow: 200000, KeepTail: 1, FinalFitLimit: 100000, Scale: 1}
	const out = int64(512)
	pending, consumed, _, err := nextAttributedSummaryChunk(projected, "", plan.Source, 0, budget.inputLimit(out), out)
	if err != nil {
		t.Fatal(err)
	}
	if err = retainPolicySummaryCursor(job, plan, nil, pending, plan.Source, "", consumed, 0, budget, out, 0, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	cursor := *job.policySummary
	job.policySummary, f.pending = nil, pending
	tamper(&cursor)
	preparedPending, err := contextplan.Project(pending, nil)
	if err != nil {
		t.Fatal(err)
	}
	captured := capturePolicyRequest(outer)
	state := policyCheckpointState{Canonical: capturePolicyRequest(pending), Pending: capturePolicyRequest(preparedPending),
		Outer: &captured, Summary: &cursor, Stream: policyStreamState{StreamID: "stream"}, ForceContextSummary: true}
	park, err := makePolicyParkPreparation(job, "park", state)
	if err != nil {
		t.Fatal(err)
	}
	f.park = park.Checkpoint
	if f.state, err = decodePolicyCheckpoint(park.Checkpoint); err != nil {
		t.Fatalf("a summary park must decode (an error here is a recovery_pending park): %v", err)
	}
	job.policyRestore, job.usageAttemptIDs = &f.state, f.state.UsageAttemptIDs
	job.policyStream = newSequencedSink(f.sink, op.configRevision, op, cmd, "stream")
	f.job = job
	return f
}

func (f *discardRestore) isParked(req seam.DispatchRequest) bool {
	return policyJSONEqual(capturePolicyRequest(req), capturePolicyRequest(f.pending))
}

// run restores the turn and reports the summary requests, the turn requests and the parked chunks sent.
func (f *discardRestore) run(t *testing.T) (summaries, turns, parked int) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f.a.runPolicyRestore(f.job) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the restored turn did not finish")
	}
	for _, req := range f.requests {
		switch {
		case req.Purpose != "context_compaction":
			turns++
		case f.isParked(req):
			parked++
			summaries++
		default:
			summaries++
		}
	}
	return summaries, turns, parked
}

// A corrupted summary park is never stuck: decode or requalification throws the
// summary away, one fresh compaction runs and the turn completes.
func TestCorruptedSummaryParkCompactsAgainAndCompletes(t *testing.T) {
	for _, tc := range []struct {
		name, stage, cause string
		tamper             func(*policySummaryCursor)
	}{
		{"bad digest", "decode", "pending request digest does not match", func(c *policySummaryCursor) { c.PendingRequestDigest = strings.Repeat("0", 64) }},
		{"bad reserve", "resume", "canonical pending request differs", func(c *policySummaryCursor) { c.PendingOutputTokens = c.OutputTokens + 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiscardRestore(t, tc.tamper, false)
			if tc.stage == "decode" && (f.state.Summary != nil || f.state.summaryDiscarded == nil ||
				!strings.Contains(f.state.summaryDiscarded.Error(), tc.cause)) {
				t.Fatalf("decode kept the summary or lost its cause: %v", f.state.summaryDiscarded)
			}
			summaries, turns, parked := f.run(t)
			_, _, results, failures := f.sink.snapshot()
			if summaries < 1 || turns != 1 || len(f.store.saved) != 1 || len(results) != 1 ||
				results[0].Outcome != seam.OutcomeCompleted || len(failures) != 0 {
				t.Fatalf("want one fresh compaction then a completed turn: %d summary calls, %d turn calls, %d checkpoints, results %v, failures %v\n%s",
					summaries, turns, len(f.store.saved), results, failures, f.logs.String())
			}
			if tc.stage == "resume" && parked != 0 {
				t.Fatalf("the discarded parked request was sent %d times", parked)
			}
			if held := joinLogLines(f.logs.String(), "message: held summary cannot resume"); len(held) != 0 {
				t.Fatalf("the turn was failed instead of compacted again: %v", held)
			}
			lines := joinLogLines(f.logs.String(), "message: parked summary discarded")
			if tc.stage == "resume" {
				if len(lines) != 1 || !strings.Contains(lines[0], "level=INFO") || !strings.Contains(lines[0], "stage=resume") ||
					!strings.Contains(lines[0], tc.cause) {
					t.Fatalf("want one INFO discard line naming %q: %v", tc.cause, lines)
				}
				t.Logf("%s", lines[0])
			}
			t.Logf("%s: %d summary calls (fresh), 1 turn call, outcome %s", tc.name, summaries, results[0].Outcome)
		})
	}
}

// A summary resume that already sent its parked request and then fails is not
// discarded and redone: the turn fails as before, with one provider call.
func TestSummaryResumeFailingAfterSendIsNotRedone(t *testing.T) {
	f := newDiscardRestore(t, func(*policySummaryCursor) {}, true)
	summaries, turns, parked := f.run(t)
	_, _, results, failures := f.sink.snapshot()
	if parked != 1 || summaries != 1 || turns != 0 || len(f.store.saved) != 0 || len(failures) != 1 ||
		len(results) != 1 || results[0].Outcome != seam.OutcomeFailed {
		t.Fatalf("want the parked request once and a failed turn: %d summary calls (%d parked), %d turn calls, results %v, failures %v",
			summaries, parked, turns, results, failures)
	}
	if lines := joinLogLines(f.logs.String(), "message: parked summary discarded"); len(lines) != 0 {
		t.Fatalf("a summary that already sent was discarded: %v", lines)
	}
	t.Logf("parked request sent %d time(s), turn %s: %s", parked, results[0].Outcome, failures[0].Error.Code)
}

// A dispatch park still sends its exact prepared boundary; a summary park whose
// summary was discarded leaves preparation to compact again from its outer request.
func TestReconstructSendsPendingOnlyForDispatchParks(t *testing.T) {
	f := newDiscardRestore(t, func(c *policySummaryCursor) { c.PendingRequestDigest = strings.Repeat("0", 64) }, false)
	req, err := f.a.reconstructPolicyRequest(context.Background(), f.job, f.state)
	if err != nil || f.job.policyPendingRequest != nil || req.Purpose != "" || req.WorkingTurns == nil {
		t.Fatalf("discarded summary: err %v, pending %v, purpose %q", err, f.job.policyPendingRequest != nil, req.Purpose)
	}
	dispatch := policyCheckpointState{Canonical: *f.state.Outer, Pending: *f.state.Outer}
	if _, err = f.a.reconstructPolicyRequest(context.Background(), f.job, dispatch); err != nil || f.job.policyPendingRequest == nil {
		t.Fatalf("dispatch park lost its prepared boundary: %v", err)
	}
}

// withSummaryField re-encodes checkpoint with one extra key in its cursor, as a
// build that wrote a field this build does not read would have.
func withSummaryField(t *testing.T, checkpoint seam.PolicyParkCheckpoint, key string, value any) seam.PolicyParkCheckpoint {
	t.Helper()
	var state, summary map[string]any
	if err := json.Unmarshal(checkpoint.State, &state); err != nil {
		t.Fatal(err)
	}
	if summary, _ = state["summary"].(map[string]any); summary == nil {
		t.Fatal("checkpoint has no summary")
	}
	summary[key] = value
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint.State = raw
	return checkpoint
}

// A summary park whose cursor does not load cleanly still decodes: the summary
// is discarded with its real cause, never a park stuck recovery_pending. That
// covers a tampered digest, a reserve out of range, and a cursor written by a
// fingerprint build (pending_digest_version, which this build does not read).
func TestDecodeDiscardsSummaryThatDoesNotLoad(t *testing.T) {
	r, preps := parkedRun(t, fixedWindow(4096), 0, fullCapsAfterFirst)
	checkpoint := preps[parkOf(t, r, compactRetry)].Checkpoint
	if state, err := decodePolicyCheckpoint(checkpoint); err != nil || state.Summary == nil || state.summaryDiscarded != nil {
		t.Fatalf("untouched park: summary kept %v, discarded %v, err %v", state.Summary != nil, state.summaryDiscarded, err)
	}
	for _, tc := range []struct {
		name, want string
		park       seam.PolicyParkCheckpoint
	}{
		{"tampered digest", "pending request digest does not match", tamperedCheckpoint(t, checkpoint, func(c *policySummaryCursor) { c.PendingRequestDigest = strings.Repeat("0", 64) })},
		{"reserve over the window", "pending_output", tamperedCheckpoint(t, checkpoint, func(c *policySummaryCursor) { c.PendingOutputTokens = c.WindowTokens })},
		{"fingerprint-build cursor", `unknown field "pending_digest_version"`, withSummaryField(t, checkpoint, "pending_digest_version", "pending-v2")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, err := decodePolicyCheckpoint(tc.park)
			if err != nil || state.Summary != nil || state.Outer == nil || state.summaryDiscarded == nil ||
				!strings.Contains(state.summaryDiscarded.Error(), tc.want) {
				t.Fatalf("want the summary discarded naming %q: kept %v, discarded %v, err %v", tc.want, state.Summary != nil, state.summaryDiscarded, err)
			}
			t.Logf("discarded: %v", state.summaryDiscarded)
		})
	}
}
