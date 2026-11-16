package workexecution

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimSpace(b.buf.String()), "\n")
}

// A restarted child held again and again for the same cause warns once per
// cause, whichever conversation the cause was met in, and its settlement is
// one line carrying what the attempts waited on.
func TestRestartHoldWarnsOncePerCause(t *testing.T) {
	out := &lockedBuffer{}
	e := &Executor{log: slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	entry := &restartEntry{candidate: conversation.ChildRestartCandidate{Origin: "origin-1"}}
	c := conversation.ChildRestartCase{Inspection: conversation.RestartInspection{TranscriptBytes: 19 << 20, Transcripts: 40, Deadline: 49 * time.Second}}
	deadline := func(conversation string) error {
		return at("classify_restart_child", fmt.Errorf("read retained child work outcomes: %w",
			fmt.Errorf("work replay: inspect retained conversation %s: %w", conversation, context.DeadlineExceeded)))
	}
	changed := at("classify_restart_child", fmt.Errorf("read retained child work outcomes: %w", errors.New("work replay: retained transcript changed during inspection")))
	for _, err := range []error{deadline("conversation-a"), changed, deadline("conversation-b"), changed, deadline("conversation-a")} {
		entry.attempts++
		entry.held++
		entry.retry = nextRestartRetry(entry.retry)
		e.restartHeld(entry, c, err, 1200*time.Millisecond)
	}
	c.Case, c.ResultID = conversation.RestartNoDelivery, ""
	entry.attempts++
	e.restartSettled(entry, c, 900*time.Millisecond, 0)
	var warns, debugs, infos int
	for _, line := range out.lines() {
		t.Log(line)
		switch {
		case strings.Contains(line, "level=WARN"):
			warns++
		case strings.Contains(line, "level=DEBUG"):
			debugs++
		case strings.Contains(line, "level=INFO") && strings.Contains(line, "restart result reconciled"):
			infos++
			for _, field := range []string{"attempt=6", "held_attempts=5", "deadline=49s", "transcript_bytes=19922944", "elapsed=900ms"} {
				if !strings.Contains(line, field) {
					t.Errorf("settlement line lacks %s", field)
				}
			}
		}
	}
	if warns != 2 || debugs != 3 || infos != 1 {
		t.Fatalf("want 2 WARN (one per cause), 3 DEBUG repeats and 1 settlement INFO; got %d, %d, %d", warns, debugs, infos)
	}
}
