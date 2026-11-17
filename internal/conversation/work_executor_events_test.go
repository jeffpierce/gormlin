package conversation_test

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/workexecution"
)

type passLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *passLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// passes counts the executor's pass lines that name cause among what woke them.
func (l *passLog) passes(cause string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, line := range strings.Split(l.buf.String(), "\n") {
		if strings.Contains(line, `msg="work executor pass"`) && strings.Contains(line, cause) {
			n++
		}
	}
	return n
}

// The executor's pass follows the store's own report of a change: enrolled work and an inbox change each wake
// a pass promptly, with the change named as its cause. A captured result does not wake it: the executor is
// the capturer, and the DAG executor is the one that acts on a capture.
func TestExecutorPassFollowsTheStoresWorkChange(t *testing.T) {
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := &passLog{}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := conversation.NewStore(h, log)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	authority := message.New(message.Config{Store: s, Journal: s})
	defer authority.Close()
	e, err := workexecution.New(context.Background(), workexecution.Config{Store: s, Messages: authority, Logger: log,
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 1}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	wait := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not happen within two seconds", what)
			}
		}
	}
	wait("the catch-up pass", func() bool { return out.passes("catch_up") == 1 })
	conversation.SignalWorkForTest(conversation.WorkChangeCapture)
	conversation.SignalWorkForTest(conversation.WorkChangeEnrollment)
	wait("a pass for the enrolled work", func() bool { return out.passes("enrollment") == 1 })
	conversation.SignalWorkForTest(conversation.WorkChangeInbox)
	wait("a pass for the inbox change", func() bool { return out.passes("woken_by=inbox") >= 1 })
	if got := out.passes("capture"); got != 0 {
		t.Fatalf("%d passes named a capture as their cause; the executor does not act on captures", got)
	}
}
