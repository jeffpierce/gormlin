package workexecution

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
)

// A failed owed pass is retried, so at --log-level error it is one INFO per
// pass with its cause, one WARN per failing wait whatever the later causes,
// no ERROR, and the recovered receipt only once the failing step works. A
// pass whose only failure is the inbox queue read writes none of these: that
// read writes its own, so its outage has one recovered receipt, the queue's.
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
		e.retry.arm(owed{inbox: true}) // as resumeInbox does
		e.passFailed(errors.Join(queueRead))
	}
	e.retry.disarm(owed{inbox: true}) // the read works again
	e.passWorked()
	if count("INFO", "reconcile pass failed") != 0 || count("WARN", "reconcile still failing") != 0 || count("INFO", "reconcile recovered") != 0 ||
		e.failedPasses.count != 0 || strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("an inbox queue read outage: want no reconcile INFO, WARN, recovered or ERROR (failed_passes=%d):\n%s", e.failedPasses.count, buf.String())
	}

	for range 3 { // a pass that failed another step too still counts
		e.retry.arm(owed{work: true, inbox: true})
		e.passFailed(errors.Join(at("list_enrolled_work", errors.New("disk busy")), queueRead))
	}
	e.retry.disarm(owed{work: true, inbox: true})
	e.passWorked()
	if count("INFO", "reconcile pass failed") != 3 || count("WARN", "reconcile still failing") != 1 || count("INFO", "reconcile recovered") != 1 {
		t.Fatalf("mixed passes: want 3 INFO, 1 WARN, 1 recovered:\n%s", buf.String())
	}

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

// A configuration read that fails on a jobs-only pass arms only the recovery
// retry, and an inbox-only pass reads no configuration. So an inbox pass that
// works between such failures does not end the failing wait: no recovered
// receipt, the WARN latch is kept (one WARN for the whole outage), and the
// wait ends with one recovered receipt when a configuration read works.
func TestFailedConfigReadKeepsTheFailingWait(t *testing.T) {
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	s := conversation.NewStore(h, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	authority := message.New(message.Config{Store: s, Journal: s})
	t.Cleanup(authority.Close)
	var buf bytes.Buffer
	dh := diag.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	dh.SetLevel(slog.LevelError)
	configErr := errors.New("settings file is locked by another process")
	e := &Executor{store: s, messages: authority, ctx: context.Background(), log: slog.New(dh).With("module", "conversation"),
		readConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 1}, configErr }}
	count := func(level, msg string) int {
		return strings.Count(buf.String(), `"level":"`+level+`","msg":"`+msg+`"`)
	}

	for range 2 {
		for range 3 {
			e.tick(owed{jobs: true}) // the configuration read fails
		}
		e.tick(owed{inbox: true}) // the inbox step works; the configuration is still unread
	}
	if count("INFO", "reconcile pass failed") != 6 || count("WARN", "reconcile still failing") != 1 || count("INFO", "reconcile recovered") != 0 ||
		e.failedPasses.count != 6 || !e.failedPasses.warned {
		t.Fatalf("one outage of the configuration read: want 6 INFO, 1 WARN, no recovered, the wait kept (count=%d warned=%v):\n%s",
			e.failedPasses.count, e.failedPasses.warned, buf.String())
	}

	configErr = nil
	e.tick(owed{jobs: true})
	if count("INFO", "reconcile recovered") != 1 || e.failedPasses.count != 0 || strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("a clean configuration read: want one recovered receipt, the wait ended, no ERROR:\n%s", buf.String())
	}
}
