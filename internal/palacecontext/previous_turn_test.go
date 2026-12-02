package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// fakeTurnWhiff answers the message's own query with own and the previous
// turn's query with previous, each filtered by its own habituation, as
// NewStoreWhiff's two pipelines do; calls counts the whiffs it ran.
type fakeTurnWhiff struct {
	own, previous []palace.WhiffRenderedHit
	calls         int
	last          WhiffRequest
}

func (f *fakeTurnWhiff) Whiff(_ context.Context, req WhiffRequest) (WhiffResult, error) {
	f.calls++
	f.last = req
	keep := func(hits []palace.WhiffRenderedHit, skip func(string, int64) bool) []palace.WhiffRenderedHit {
		var out []palace.WhiffRenderedHit
		for _, hit := range hits {
			if skip == nil || !skip(hit.Database, hit.MemoryID) {
				out = append(out, hit)
			}
		}
		return out
	}
	var result WhiffResult
	if req.Prompt != "" {
		result.Hits = keep(f.own, req.Skip)
	}
	if req.ContextQuery != "" {
		result.PreviousTurnHits = keep(f.previous, req.ContextSkip)
	}
	return result, nil
}

func logRecords(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) == nil {
			lines = append(lines, entry)
		}
	}
	logs.Reset()
	return lines
}

var restartTurn = seam.PalacePreviousTurn{Source: seam.PalacePreviousSourceTurn,
	User:      "the transient embed failure keeps showing up as a WARN, is that right?",
	Assistant: "No: a failure that clears itself on retry is not a WARN. Options: A) demote it B) count a streak. Want me to fix it?"}

// w2ctx review C1: on adedb8f64 the context meter's estimate ran the
// previous-turn whiff and habituated its hits under the empty topic, so the
// real 'Yes, do it.' that followed lost gormlin:284 and prime:401. An estimate
// now runs no whiff, records nothing and logs nothing above DEBUG, and the
// real follow-up gets exactly what it gets with no estimate before it.
func TestEstimateThenShortFollowUpGetsTheSameHits(t *testing.T) {
	previous := hitsOf("gormlin:284", "prime:401")
	run := func(estimateFirst bool) (seam.PalaceTurnContext, *fakeTurnWhiff, []map[string]any) {
		var logs bytes.Buffer
		whiff := &fakeTurnWhiff{previous: previous}
		service := New(nil, whiff, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		var estimateLogs []map[string]any
		if estimateFirst {
			if _, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
				ConversationID: "c1", Database: "prime", Estimate: true, Previous: restartTurn}); err != nil {
				t.Fatal(err)
			}
			if whiff.calls != 0 {
				t.Fatalf("the estimate ran %d whiff queries", whiff.calls)
			}
			estimateLogs = logRecords(t, &logs)
		}
		out, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
			ConversationID: "c1", Database: "prime", Prompt: "Yes, do it.", Previous: restartTurn})
		if err != nil {
			t.Fatal(err)
		}
		return out, whiff, estimateLogs
	}
	without, _, _ := run(false)
	with, whiff, estimateLogs := run(true)
	if with.Text != without.Text || with.PreviousTurnWhiffCount != 2 || whiff.last.ContextQuery == "" {
		t.Fatalf("after an estimate: %d previous-turn whiffs (want 2), text equal=%v", with.PreviousTurnWhiffCount, with.Text == without.Text)
	}
	for _, line := range estimateLogs {
		if line["level"] != "DEBUG" {
			t.Fatalf("the estimate logged at %v: %v", line["level"], line)
		}
	}
}

// The estimate's size stand-in is the previous-turn whiffs the last real turn
// of the conversation rendered; it is counted, not retrieved, and a second
// estimate is no different (nothing recorded).
func TestEstimateCountsTheLastRealPreviousTurnWhiffs(t *testing.T) {
	whiff := &fakeTurnWhiff{previous: hitsOf("gormlin:284", "prime:401")}
	service := New(nil, whiff, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
	estimate := seam.PalaceTurnContextRequest{ConversationID: "c2", Database: "prime", Estimate: true}
	if before, _ := service.PreparePalaceTurnContext(context.Background(), estimate); before.Text != "" {
		t.Fatalf("estimate before any real turn carried %q", before.Text)
	}
	real, _ := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: "c2", Database: "prime", Prompt: "Yes, do it.", Previous: restartTurn})
	calls := whiff.calls
	for range 2 {
		got, _ := service.PreparePalaceTurnContext(context.Background(), estimate)
		if got.PreviousTurnWhiffCount != real.PreviousTurnWhiffCount || previousJSON(t, got.Text) != previousJSON(t, real.Text) || whiff.calls != calls {
			t.Fatalf("estimate: %d previous-turn whiffs in %d B (real %d in %d B), whiff calls %d->%d",
				got.PreviousTurnWhiffCount, len(got.Text), real.PreviousTurnWhiffCount, len(real.Text), calls, whiff.calls)
		}
	}
}

func previousJSON(t *testing.T, text string) string {
	t.Helper()
	var envelope struct {
		Previous json.RawMessage `json:"previous_turn_whiffs"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		t.Fatal(err)
	}
	return string(envelope.Previous)
}

// R3 must not come back through the second query: an acknowledgement closes
// the topic and runs no whiff at all, the previous turn's included, and the
// prepared line says why. A continuation ('Yes, do it.') still gets them.
func TestAcknowledgementGetsNoPreviousTurnWhiffs(t *testing.T) {
	for _, prompt := range []string{"nice", "thanks", "ok", "Thank you, Sandy!", "great job, thanks"} {
		var logs bytes.Buffer
		whiff := &fakeTurnWhiff{own: hitsOf("jeff:1"), previous: hitsOf("gormlin:284")}
		service := New(nil, whiff, slog.New(slog.NewJSONHandler(&logs, nil)))
		out, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
			ConversationID: "ack", Database: "prime", Prompt: prompt, Previous: restartTurn})
		prepared := logLine(logRecords(t, &logs), "palace automatic context prepared")
		if err != nil || whiff.calls != 0 || out.WhiffCount != 0 || prepared == nil || prepared["whiff_skip"] != "prompt_acknowledgement" {
			t.Fatalf("%q: %d whiff calls, %d whiffs, prepared %v (err %v)", prompt, whiff.calls, out.WhiffCount, prepared, err)
		}
	}
	whiff := &fakeTurnWhiff{previous: hitsOf("gormlin:284")}
	out, _ := New(nil, whiff, nil).PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: "go", Database: "prime", Prompt: "Yes, do it.", Previous: restartTurn})
	if out.PreviousTurnWhiffCount != 1 {
		t.Fatalf("'Yes, do it.' got %d previous-turn whiffs, want 1", out.PreviousTurnWhiffCount)
	}
}

// Previous-turn hits are habituated under the previous turn's topic, not the
// follow-up's empty one: the same follow-up after a different previous turn
// still gets them; after the same previous turn it does not repeat them.
func TestPreviousTurnHitsHabituateUnderThePreviousTopic(t *testing.T) {
	whiff := &fakeTurnWhiff{previous: hitsOf("gormlin:284")}
	service := New(nil, whiff, nil)
	turn := func(previous seam.PalacePreviousTurn) int {
		out, _ := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
			ConversationID: "topics", Database: "prime", Prompt: "Fix it.", Previous: previous})
		return out.PreviousTurnWhiffCount
	}
	other := seam.PalacePreviousTurn{User: "why does the Thor's Hammer recall come back empty?", Assistant: "The gate rejected both exact matches as ambiguous."}
	if first, second, repeat := turn(restartTurn), turn(other), turn(other); first != 1 || second != 1 || repeat != 0 {
		t.Fatalf("previous-turn whiffs per turn = %d, %d, %d; want 1, 1, 0", first, second, repeat)
	}
}

// w2ctx review C3: previous_turn_whiffs have their own byte budget, and on a
// bootstrap turn they are dropped before anything else, never pushing out
// the handoff or a stub; every cut is named on the prepared line.
func TestPreviousTurnWhiffsHaveTheirOwnEnvelopeBudget(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	var logs bytes.Buffer
	whiff := &fakeTurnWhiff{own: hits[:7], previous: hits[7:]}
	service := New(fixedBootstrap(boot), whiff, slog.New(slog.NewJSONHandler(&logs, nil)))
	out, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		ConversationID: "budget", Database: "prime", Bootstrap: true, Prompt: "I like Option C. Let's do it.", Previous: restartTurn})
	if err != nil {
		t.Fatal(err)
	}
	var envelope contextEnvelope
	if err := json.Unmarshal([]byte(out.Text), &envelope); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(envelope.PreviousTurnWhiffs)
	if len(envelope.PreviousTurnWhiffs) > 0 && len(raw) > previousTurnWhiffMaxBytes {
		t.Fatalf("previous_turn_whiffs %d B over their %d B budget", len(raw), previousTurnWhiffMaxBytes)
	}
	if envelope.Bootstrap == nil || envelope.Bootstrap.Handoff == nil || len(missingStubs(boot, envelope)) > 0 && len(envelope.PreviousTurnWhiffs) > 0 {
		t.Fatalf("a previous-turn whiff was kept while the handoff or a stub was cut")
	}
	prepared := logLine(logRecords(t, &logs), "palace automatic context prepared")
	named, _ := prepared["envelope_cut"].(string)
	named += "," + func() string { s, _ := prepared["previous_turn_whiffs_cut"].(string); return s }()
	for _, hit := range hits[7:] {
		ref := hit.Database + ":" + strconv.FormatInt(hit.MemoryID, 10)
		sent := strings.Contains(string(raw), `"MemoryID":`+strconv.FormatInt(hit.MemoryID, 10))
		if !sent && !strings.Contains(named, cutPreviousTurnWhiff+":"+ref) {
			t.Fatalf("previous-turn whiff %s left out without being named (cuts %q)", ref, named)
		}
	}
}

// capPreviousTurnWhiffs keeps the share under its byte budget on its own,
// and its cuts leave the own envelope's omitted_count and whiffs_truncated
// alone (w2ctx2 review D1).
func TestCapPreviousTurnWhiffsNamesEachCut(t *testing.T) {
	_, hits := loadBootstrapTurn(t)
	long := cloneHits(hits[:3])
	for i := range long {
		long[i].Snippet = strings.Repeat("y", 1500)
	}
	data := contextEnvelope{PreviousTurnWhiffs: long}
	capPreviousTurnWhiffs(&data)
	raw, _ := json.Marshal(data.PreviousTurnWhiffs)
	if len(raw) > previousTurnWhiffMaxBytes || len(data.previousCuts) != 3-len(data.PreviousTurnWhiffs) || data.OmittedCount != 0 || data.WhiffsTruncated {
		t.Fatalf("kept %d (%d B), cut %v, omitted %d", len(data.PreviousTurnWhiffs), len(raw), data.previousCuts, data.OmittedCount)
	}
}
