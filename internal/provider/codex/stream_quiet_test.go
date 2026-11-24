package codex

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestQuietWatchStatusLifecycle(t *testing.T) {
	started := time.Date(2026, 11, 24, 3, 52, 0, 0, time.UTC)
	watch := newQuietWatch(started)
	sink := &codexEventSpy{}
	var seq int64
	turn := turnEmitter{a: &Adapter{}, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		session: &seam.ProviderSession{}, sink: sink, seq: &seq, messageID: "message"}
	check := func(err error, wantFrames int) {
		t.Helper()
		if err != nil || len(sink.events) != wantFrames || seq != int64(wantFrames) {
			t.Fatalf("frames = %d, sequence = %d, err = %v, want %d frames",
				len(sink.events), seq, err, wantFrames)
		}
	}

	check(watch.tick(turn, started.Add(29*time.Second), false), 0)
	check(watch.tick(turn, started.Add(time.Minute), true), 0)
	toolDone := started.Add(time.Minute + time.Second)
	check(watch.progressed(turn, toolDone), 0)
	check(watch.tick(turn, toolDone.Add(29*time.Second), false), 0)
	check(watch.tick(turn, toolDone.Add(30*time.Second), false), 1)
	first := sink.events[0].ToolEvent
	var args map[string]string
	if err := json.Unmarshal(first.Arguments, &args); err != nil || first.Name != "Waiting on OpenAI" ||
		args["quiet_since"] != toolDone.Format(time.RFC3339) {
		t.Fatalf("start = %+v, args = %v, err = %v", first, args, err)
	}
	check(watch.tick(turn, toolDone.Add(65*time.Second), false), 2)
	if got := sink.events[1].ToolEvent.Note; got != "No output for 1:05" {
		t.Errorf("tick note = %q", got)
	}
	resumed := toolDone.Add(72 * time.Second)
	check(watch.progressed(turn, resumed), 3)
	if got := sink.events[2].ToolEvent.Result.Content.Blocks[0].Text; got != "OpenAI responded after 1:12 of quiet." {
		t.Errorf("recovery result = %q", got)
	}

	cause := retryCause{Attempt: 1, MaxAttempts: 5, Delay: 233 * time.Second, HTTPStatus: 429,
		ObservedAt: resumed.Add(time.Second)}
	check(watch.noteRetry(turn, cause), 5)
	retryAt := cause.ObservedAt.Add(cause.Delay).Local().Format("3:04:05 PM")
	wantNote := "OpenAI returned 429 - retry 1 of 5 at " + retryAt
	if got := sink.events[4].ToolEvent.Note; got != wantNote {
		t.Errorf("retry note = %q, want %q", got, wantNote)
	}
	check(watch.tick(turn, resumed.Add(5*time.Second), false), 6)
	if got := sink.events[5].ToolEvent.Note; got != "No output for 0:05. "+wantNote {
		t.Errorf("tick with retry note = %q", got)
	}
	cause.Attempt, cause.HTTPStatus = 2, 0
	check(watch.noteRetry(turn, cause), 7)
	if got := sink.events[6].ToolEvent.Note; got != "OpenAI retry 2 of 5 at "+retryAt {
		t.Errorf("retry note without HTTP status = %q", got)
	}
	check(watch.settle(turn, resumed.Add(6*time.Second)), 8)
	check(watch.settle(turn, resumed.Add(6*time.Second)), 8)

	second := sink.events[3].ToolEvent
	if first.ToolCallID == "" || second.ToolCallID == "" || first.ToolCallID == second.ToolCallID {
		t.Fatalf("status card IDs = %q and %q", first.ToolCallID, second.ToolCallID)
	}
	wantTypes := []seam.StreamEventType{
		seam.StreamToolStarted, seam.StreamToolProgress, seam.StreamToolCompleted,
		seam.StreamToolStarted, seam.StreamToolProgress, seam.StreamToolProgress, seam.StreamToolProgress,
		seam.StreamToolCompleted,
	}
	for i, event := range sink.events {
		wantID := first.ToolCallID
		if i >= 3 {
			wantID = second.ToolCallID
		}
		if event.EventType != wantTypes[i] || event.Sequence != int64(i) || !event.ToolEvent.Status ||
			event.ToolEvent.ToolCallID != wantID {
			t.Fatalf("frame %d = %+v, payload = %+v", i, event, event.ToolEvent)
		}
	}
}
