package conversation_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/workexecution"
)

type settleLog struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	settled map[string]int
	changed chan struct{}
}

func (l *settleLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := string(p)
	if strings.Contains(line, `msg="restart result reconciled"`) || strings.Contains(line, `msg="restarted child left for operator review"`) {
		for _, field := range strings.Fields(line) {
			if origin, ok := strings.CutPrefix(field, "work_origin_id="); ok {
				l.settled[origin]++
			}
		}
		select {
		case l.changed <- struct{}{}:
		default:
		}
	}
	return l.buf.Write(p)
}

func (l *settleLog) counts() (map[string]int, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int, len(l.settled))
	for k, v := range l.settled {
		out[k] = v
	}
	return out, l.buf.String()
}

// The restart settler runs on its own goroutine beside the reconcile loop,
// against the real store, while the parent conversation is written: every
// restarted child is settled exactly once, a retained result is captured once,
// and the loop keeps reconciling meanwhile.
func TestRestartSettlerBesideReconcileLoop(t *testing.T) {
	ctx := context.Background()
	s, fixture := conversation.NewRestartSettleFixtureForTest(t, 4<<20)
	authority := message.New(message.Config{Store: s, Journal: s})
	defer authority.Close()
	out := &settleLog{settled: map[string]int{}, changed: make(chan struct{}, 1)}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	quit, appended := make(chan struct{}), make(chan error, 1)
	go func() {
		// Bounded so the history under test stays the size the fixture made.
		for generation := int64(1 << 31); generation < 1<<31+20000; generation++ {
			select {
			case <-quit:
				appended <- nil
				return
			default:
			}
			if err := conversation.AppendTurnForTest(ctx, s, fixture.Parent, generation); err != nil {
				appended <- err
				return
			}
		}
		<-quit
		appended <- nil
	}()
	var configReads atomic.Int64
	e, err := workexecution.New(ctx, workexecution.Config{Store: s, Messages: authority, Logger: log, Interval: 20 * time.Millisecond,
		ReadConfig: func(context.Context) (config.Snapshot, error) {
			configReads.Add(1)
			return config.Snapshot{Revision: 1}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(90 * time.Second)
	for settled := false; !settled; {
		select {
		case <-out.changed:
			counts, _ := out.counts()
			settled = len(counts) == len(fixture.Origins)
		case <-deadline:
			settled = true
		}
	}
	e.Close()
	close(quit)
	if err := <-appended; err != nil {
		t.Fatal(err)
	}
	counts, text := out.counts()
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "restart") {
			t.Log(line)
		}
	}
	for _, origin := range fixture.Origins {
		if counts[string(origin)] != 1 {
			t.Errorf("origin %s settled %d times, want exactly once", origin, counts[string(origin)])
		}
	}
	for i, want := range []int{1, 1, 0} {
		if got := conversation.CapturedResultsForTest(t, s, fixture.Origins[i]); got != want {
			t.Errorf("origin %d has %d captured results, want %d", i, got, want)
		}
	}
	// Each restart attempt reads the configuration once; more reads than
	// attempts are the reconcile loop's own passes, made meanwhile.
	attempts := strings.Count(text, "restart result reconciled") + strings.Count(text, "restarted child delivery held") +
		strings.Count(text, "left for operator review") + strings.Count(text, "lacks parent selection")
	if reads := configReads.Load(); reads <= int64(attempts) {
		t.Errorf("the reconcile loop did not run beside the settler: %d configuration reads for %d restart attempts", reads, attempts)
	}
}
