package message

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Durable summary parks through the real encode/decode boundary: the summary
// code retains its cursor, the provider boundary (admitProviderBoundary with
// policy parks on) builds the checkpoint with preparePolicyPark, and
// decodePolicyCheckpoint reads it back as RestorePolicyPark does
// (policy_restore.go:34) before the summary resumes from the decoded state.

// parkRecorder admits every request through the prepared (parkable) path and
// keeps the checkpoint a ceiling at that boundary would have parked.
type parkRecorder struct {
	samplingUsage
	preps []seam.PolicyParkPreparation
}

func (u *parkRecorder) BeginPreparedAttempt(ctx context.Context, attr seam.UsageAttribution, prep seam.PolicyParkPreparation) error {
	u.preps = append(u.preps, prep)
	return u.BeginAttempt(ctx, attr)
}

func briefReply(sink seam.StreamSink, text string) (seam.DispatchOutcome, error) {
	_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: text}}}})
	return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
}

// parkedRun summarizes the join conversation with policy parks on. out is the
// initial output reserve (0: the window's own); capped picks the requests the
// provider answers with an output cap. It returns each request's checkpoint.
func parkedRun(t *testing.T, window func(seam.DispatchRequest) int64, out int64, capped func(int, seam.DispatchRequest) bool) (*joinRun, []seam.PolicyParkPreparation) {
	t.Helper()
	r := &joinRun{outer: joinOuter()}
	var err error
	if r.project, err = contextplan.Project(r.outer, nil); err != nil {
		t.Fatal(err)
	}
	if r.plan, err = contextplan.Prepare(r.outer, nil, 1, contextplan.SourceViewAttributed); err != nil {
		t.Fatal(err)
	}
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		r.requests = append(r.requests, req)
		r.parks = append(r.parks, *r.job.policySummary)
		if capped(len(r.requests), req) {
			return seam.DispatchOutcome{StopReason: seam.StopReasonMaxTokens}, nil
		}
		return briefReply(sink, steadyBrief(0))
	}}
	usage := &parkRecorder{}
	var logs bytes.Buffer
	a := samplingAuthority(&usage.samplingUsage)
	a.usageStore, a.policyParks = usage, true
	a.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.job = samplingTurnJob(adapter)
	r.job.cmd, r.job.policyOuterRequest = r.outer.Command, &r.outer
	r.job.policyStream = newSequencedSink(&fakeSink{}, seam.ConfigRevisionInt(1), r.job.op, r.job.cmd, "stream")
	w := window(r.project)
	if out == 0 {
		if out, err = contextSummaryOutputReserve(w); err != nil {
			t.Fatal(err)
		}
	}
	budget := contextSummaryBudget{Window: w, ProviderWindow: w, PreparationWindow: w, KeepTail: 1, FinalFitLimit: w, Scale: 1}
	// A real park knows the request it shrinks; the resumed save checks against it.
	r.summary, r.sent, _, r.err = a.summarizeContextSource(context.Background(), r.job, adapter, r.project, r.plan, nil, budget, out, 1<<30, nil, nil, false)
	r.logs = logs.String()
	if len(usage.preps) != len(r.requests) {
		t.Fatalf("%d checkpoints for %d provider requests", len(usage.preps), len(r.requests))
	}
	return r, usage.preps
}

// resumeDecoded decodes checkpoint and resumes the summary from the decoded
// state alone (its attempt ids, outer request and cursor) over a provider that
// answers every request; it returns the cursor and the requests sent.
func resumeDecoded(t *testing.T, checkpoint seam.PolicyParkCheckpoint, outer seam.DispatchRequest) (policySummaryCursor, []seam.DispatchRequest, *parkSaveStore, error) {
	t.Helper()
	state, err := decodePolicyCheckpoint(checkpoint)
	if err != nil {
		t.Fatalf("decodePolicyCheckpoint: %v", err)
	}
	var sent []seam.DispatchRequest
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		sent = append(sent, req)
		return briefReply(sink, "REQUESTS: resumed")
	}}
	a := samplingAuthority(&samplingUsage{})
	store := &parkSaveStore{}
	a.store = store
	job := samplingTurnJob(adapter)
	job.cmd, job.usageAttemptIDs = outer.Command, append([]seam.OpaqueID(nil), state.UsageAttemptIDs...)
	job.policyStream = newSequencedSink(&fakeSink{}, seam.ConfigRevisionInt(1), job.op, job.cmd, state.Stream.StreamID)
	_, err = a.resumePolicySummary(context.Background(), job, adapter, outer, state)
	return *state.Summary, sent, store, err
}

// checkSentOnce: the resume's first provider call is the retained request, with
// its instruction and reserve, it is sent exactly once, and the resume goes on
// to a saved checkpoint that counts every attempt.
func checkSentOnce(t *testing.T, kind string, cursor policySummaryCursor, sent []seam.DispatchRequest, store *parkSaveStore, err error) {
	t.Helper()
	same := 0
	for _, req := range sent {
		if cursor.pendingRequestMatches(req) {
			same++
		}
	}
	compact, _ := cursor.pendingInstruction()
	if len(sent) == 0 || same != 1 || !cursor.pendingRequestMatches(sent[0]) || isCompactRequest(sent[0]) != compact ||
		sent[0].MaxTokens != cursor.pendingOutputTokens() {
		t.Fatalf("%s: the retained request was not sent first and once: %d of %d calls match, err %v", kind, same, len(sent), err)
	}
	if err != nil || store.saved == nil || len(store.saved.SummaryUsageAttemptIDs) != len(cursor.CompletedAttemptIDs)+len(sent) {
		t.Fatalf("%s: resume did not finish: err %v, saved %+v", kind, err, store.saved)
	}
	t.Logf("%s: decoded, resumed with %d provider calls, retained request sent once (compact=%v retry=%v reserve=%d initial=%d digest=%q)",
		kind, len(sent), compact, cursor.RetryPending, cursor.pendingOutputTokens(), cursor.OutputTokens, cursor.PendingDigestVersion)
}

func fixedWindow(w int64) func(seam.DispatchRequest) int64 {
	return func(seam.DispatchRequest) int64 { return w }
}

// framingWindow leaves the full instruction no room for chunk 1 at reserve
// out, while the compact request at half that reserve frames.
func framingWindow(t *testing.T, out int64) func(seam.DispatchRequest) int64 {
	return func(base seam.DispatchRequest) int64 {
		w := out + fullAt(base, "") - 8
		if compactAt(base, "") > w-out/2 {
			t.Fatal("test setup: the compact request cannot frame chunk 1")
		}
		return w
	}
}

func nthCapped(n int) func(int, seam.DispatchRequest) bool {
	return func(i int, _ seam.DispatchRequest) bool { return i == n }
}

func fullCapsAfterFirst(n int, req seam.DispatchRequest) bool { return n > 1 && !isCompactRequest(req) }

// parkOf is the index of the first request the run sent that match picks.
func parkOf(t *testing.T, r *joinRun, match func(seam.DispatchRequest, policySummaryCursor) bool) int {
	t.Helper()
	for i := range r.requests {
		if match(r.requests[i], r.parks[i]) {
			return i
		}
	}
	t.Fatalf("no such request among %d (err %v)\n%s", len(r.requests), r.err, r.logs)
	return -1
}

func laterFullFirst(req seam.DispatchRequest, c policySummaryCursor) bool {
	return !isCompactRequest(req) && !req.ContextSummaryRetry && c.ChunkIndex > 0
}

func fullRetry(req seam.DispatchRequest, _ policySummaryCursor) bool {
	return !isCompactRequest(req) && req.ContextSummaryRetry
}

func compactFirst(req seam.DispatchRequest, _ policySummaryCursor) bool {
	return isCompactRequest(req) && !req.ContextSummaryRetry
}

func compactRetry(req seam.DispatchRequest, _ policySummaryCursor) bool {
	return isCompactRequest(req) && req.ContextSummaryRetry
}

type parkKindCase struct {
	kind   string
	window func(seam.DispatchRequest) int64
	out    int64
	capped func(int, seam.DispatchRequest) bool
	match  func(seam.DispatchRequest, policySummaryCursor) bool
}

// Every kind of park the live capture writes decodes and resumes, sending the
// retained request exactly once.
func TestEverySummaryParkKindDecodesAndResumesOnce(t *testing.T) {
	for _, tc := range []parkKindCase{
		{"full first attempt", fixedWindow(8192), 0, nthCapped(2), laterFullFirst},
		{"full retry after a cap", fixedWindow(8192), 0, nthCapped(2), fullRetry},
		{"compact first attempt (framing fallback)", framingWindow(t, framingTestOut), framingTestOut, neverCapped, compactFirst},
		{"compact fallback after a full-instruction cap", fixedWindow(4096), 0, fullCapsAfterFirst, compactRetry},
		{"compact larger-reserve retry after a compact cap", framingWindow(t, 2048), 2048, firstAttemptCompactCaps, compactRetry},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			r, preps := parkedRun(t, tc.window, tc.out, tc.capped)
			i := parkOf(t, r, tc.match)
			p := r.parks[i]
			t.Logf("parked request %d: chunk=%d completed=%d compact=%v retry=%v reserve=%d initial=%d window=%d",
				i+1, p.ChunkIndex+1, len(p.CompletedAttemptIDs), isCompactRequest(r.requests[i]), p.RetryPending, p.PendingOutputTokens, p.OutputTokens, p.ProviderWindowTokens)
			cursor, sent, store, err := resumeDecoded(t, preps[i].Checkpoint, r.outer)
			checkSentOnce(t, tc.kind, cursor, sent, store, err)
		})
	}
}

// A park ef0e2c986 wrote (testdata/legacy_summary_park_ef0e2c986.json is that
// build's own state: no PendingDigestVersion, no instruction marker) still
// decodes under its legacy digest and resumes, sending its pending chunk once.
func TestEf0e2c986SummaryParkDecodesAndResumes(t *testing.T) {
	park, _, _, _ := loadLegacyPark(t)
	state := park.State
	canonical, err := json.Marshal(state.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	legacy := sha256.Sum256(canonical)
	if c := state.Summary; c.PendingDigestVersion != "" || c.PendingInstructionVersion != "" || c.PendingRequestDigest != hex.EncodeToString(legacy[:]) {
		t.Fatalf("fixture is not an ef0e2c986 legacy cursor: %+v", c)
	}
	state.Stream = policyStreamState{StreamID: "stream"}
	job := &dispatchJob{op: &opState{operationID: "operation"}, usageAttemptIDs: []seam.OpaqueID{"attempt-1"}}
	prepared, err := makePolicyParkPreparation(job, "attempt-2", state)
	if err != nil {
		t.Fatal(err)
	}
	outer := legacyParkFixtureRequest()
	sampling := samplingTurnJob(nil).policyOuterRequest
	outer.Binding, outer.Credential = sampling.Binding, sampling.Credential
	cursor, sent, store, err := resumeDecoded(t, prepared.Checkpoint, outer)
	checkSentOnce(t, "ef0e2c986 legacy park", cursor, sent, store, err)
}

// tamperedCheckpoint re-encodes checkpoint with its cursor changed; the pending
// request, and so the boundary digest, is untouched.
func tamperedCheckpoint(t *testing.T, checkpoint seam.PolicyParkCheckpoint, tamper func(*policySummaryCursor)) seam.PolicyParkCheckpoint {
	t.Helper()
	var state policyCheckpointState
	if err := json.Unmarshal(checkpoint.State, &state); err != nil || state.Summary == nil {
		t.Fatalf("checkpoint state: %v", err)
	}
	tamper(state.Summary)
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint.State = raw
	return checkpoint
}

// Decode refuses a cursor no producer wrote: an unknown digest version (even
// one carrying the legacy digest: it is never read as legacy), a tampered
// digest, and a compact park whose reserve breaks its kind's relation. The
// same park with a legacy digest (as builds before pending-v2 wrote it) decodes.
func TestDecodeRefusesSummaryParksNoProducerWrote(t *testing.T) {
	r, preps := parkedRun(t, fixedWindow(4096), 0, fullCapsAfterFirst)
	i := parkOf(t, r, compactRetry)
	var state policyCheckpointState
	if err := json.Unmarshal(preps[i].Checkpoint.State, &state); err != nil {
		t.Fatal(err)
	}
	canonical, _ := json.Marshal(state.Canonical)
	sum := sha256.Sum256(canonical)
	legacy := hex.EncodeToString(sum[:])
	for _, tc := range []struct {
		name, want string
		tamper     func(*policySummaryCursor)
	}{
		{"legacy digest", "", func(c *policySummaryCursor) { c.PendingDigestVersion, c.PendingRequestDigest = "", legacy }},
		{"unknown digest version", "unknown pending request digest version", func(c *policySummaryCursor) { c.PendingDigestVersion, c.PendingRequestDigest = "pending-v9", legacy }},
		{"tampered digest", "pending request digest does not match", func(c *policySummaryCursor) { c.PendingRequestDigest = strings.Repeat("0", 64) }},
		{"compact retry reserve off its kind", "compact retry reserve", func(c *policySummaryCursor) { c.PendingOutputTokens++ }},
		{"compact first attempt at the full reserve", "compact first attempt reserve", func(c *policySummaryCursor) {
			c.RetryPending, c.PendingOutputTokens = false, c.OutputTokens
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodePolicyCheckpoint(tamperedCheckpoint(t, preps[i].Checkpoint, tc.tamper))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want a refusal naming %q, got %v", tc.want, err)
			}
			t.Logf("refused: %v", err)
		})
	}
}
