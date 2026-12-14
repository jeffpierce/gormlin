package workexecution

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
)

// A failed owed pass is retried, so at --log-level error it is one INFO per
// pass with its cause, one WARN per failing wait whatever the later causes,
// no WARN when its only failure is the inbox queue read (that read writes its
// own), no ERROR, and the recovered receipt only once the failing step works.
func TestFailedPassesAreRetriedFailures(t *testing.T) {
	var buf bytes.Buffer
	h := diag.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetLevel(slog.LevelError)
	e := &Executor{log: slog.New(h).With("module", "conversation")}
	count := func(level, msg string) int {
		return strings.Count(buf.String(), `"level":"`+level+`","msg":"`+msg+`"`)
	}

	queueRead := at("resume_pending_inbox", errors.Join(&conversation.InboxQueueReadError{Err: errors.New("Incorrect function.")}))
	for range 5 {
		e.retry.arm(owed{inbox: true})
		e.passFailed(queueRead)
	}
	if count("INFO", "reconcile pass failed") != 5 || count("WARN", "reconcile still failing") != 0 || strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("inbox queue read passes: want 5 INFO, no WARN, no ERROR:\n%s", buf.String())
	}
	e.retry.disarm(owed{inbox: true})
	e.passWorked()

	buf.Reset()
	for i := range 6 {
		e.retry.arm(owed{work: true})
		e.passFailed(at("list_enrolled_work", errors.New("cause "+string(rune('a'+i)))))
		e.passWorked() // another step's pass worked; the work step still fails
	}
	if count("INFO", "reconcile pass failed") != 6 || count("WARN", "reconcile still failing") != 1 || count("INFO", "reconcile recovered") != 0 {
		t.Fatalf("one failing wait with changing causes: want 6 INFO, 1 WARN, no recovered:\n%s", buf.String())
	}
	e.retry.disarm(owed{work: true})
	e.passWorked()
	if count("INFO", "reconcile recovered") != 1 || strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("want one recovered receipt and no ERROR:\n%s", buf.String())
	}
}
