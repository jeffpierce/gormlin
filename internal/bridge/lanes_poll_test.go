package bridge

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// A polling read's lane lines log under the poll module; any other read stays under bridge.
func TestLaneLinesOfAPollingReadLogUnderPoll(t *testing.T) {
	var out syncBuffer
	l := NewLanes(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer l.Close(context.Background())
	done := make(chan struct{}, 2)
	l.MarkPoll("poll-1")
	l.Submit(seam.LaneDiagnostic, "poll-1", func(context.Context) { done <- struct{}{} })
	l.Submit(seam.LaneDiagnostic, "other-1", func(context.Context) { done <- struct{}{} })
	<-done
	<-done
	l.Close(context.Background())
	for _, line := range strings.Split(out.String(), "\n") {
		switch {
		case strings.Contains(line, "correlation_id=poll-1") && !strings.Contains(line, "module=poll"):
			t.Errorf("polling read line not under poll: %s", line)
		case strings.Contains(line, "correlation_id=other-1") && !strings.Contains(line, "module=bridge"):
			t.Errorf("ordinary read line not under bridge: %s", line)
		}
	}
	if !strings.Contains(out.String(), "msg=job.settled module=poll") {
		t.Fatalf("no job.settled under poll:\n%s", out.String())
	}
}
