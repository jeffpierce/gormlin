package statewatch

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHubRaisesOnlySubscribedTopics(t *testing.T) {
	hub := NewHub()
	alerts := hub.Subscribe(seam.StateTopicAlerts)
	all := hub.Subscribe()
	hub.Changed(seam.StateTopicJobs, "", 0)
	select {
	case <-alerts.C():
		t.Fatal("a jobs change raised the alerts subscriber")
	default:
	}
	select {
	case <-all.C():
	default:
		t.Fatal("a subscriber of every topic was not raised")
	}
	hub.Changed(seam.StateTopicAlerts, "", 0)
	hub.Changed(seam.StateTopicAlerts, "", 0)
	<-alerts.C()
	select {
	case <-alerts.C():
		t.Fatal("two changes before a read were two wakes")
	default:
	}
	alerts.Close()
	hub.Changed(seam.StateTopicAlerts, "", 0)
	select {
	case <-alerts.C():
		t.Fatal("a closed signal was raised")
	default:
	}
}

type passLog struct {
	mu    sync.Mutex
	times []time.Time
}

func (p *passLog) add(at time.Time) {
	p.mu.Lock()
	p.times = append(p.times, at)
	p.mu.Unlock()
}

func (p *passLog) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.times)
}

func (p *passLog) at(i int) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.times[i]
}

func waitCount(t *testing.T, p *passLog, want int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for p.count() < want {
		if time.Now().After(deadline) {
			t.Fatalf("passes = %d, want %d within %s", p.count(), want, within)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLoopIdlesUntilWokenAndRunsPromptly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wake := NewSignal()
	var log passLog
	go Loop{Wake: wake.C(), Pass: func(now time.Time) time.Time { log.add(now); return time.Time{} }}.Run(ctx)
	waitCount(t, &log, 1, time.Second)
	time.Sleep(300 * time.Millisecond)
	if n := log.count(); n != 1 {
		t.Fatalf("an idle loop ran %d passes with no change", n)
	}
	raised := time.Now()
	wake.Raise()
	waitCount(t, &log, 2, time.Second)
	if lag := log.at(1).Sub(raised); lag > 100*time.Millisecond {
		t.Fatalf("the pass ran %s after the change", lag)
	}
}

func TestLoopRunsAtTheMomentThePassAskedFor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var log passLog
	var first atomic.Bool
	start := time.Now()
	go Loop{Pass: func(now time.Time) time.Time {
		log.add(now)
		if first.CompareAndSwap(false, true) {
			return start.Add(200 * time.Millisecond)
		}
		return time.Time{}
	}}.Run(ctx)
	waitCount(t, &log, 2, time.Second)
	if at := log.at(1).Sub(start); at < 190*time.Millisecond || at > 400*time.Millisecond {
		t.Fatalf("the due pass ran %s after start, want about 200ms", at)
	}
	time.Sleep(300 * time.Millisecond)
	if n := log.count(); n != 2 {
		t.Fatalf("passes = %d after nothing else was due", n)
	}
}

func TestLoopGapCoalescesABurst(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wake := NewSignal()
	var log passLog
	go Loop{Wake: wake.C(), Gap: 200 * time.Millisecond, Pass: func(now time.Time) time.Time { log.add(now); return time.Time{} }}.Run(ctx)
	waitCount(t, &log, 1, time.Second)
	for i := 0; i < 20; i++ {
		wake.Raise()
		time.Sleep(5 * time.Millisecond)
	}
	waitCount(t, &log, 2, time.Second)
	time.Sleep(300 * time.Millisecond)
	if n := log.count(); n != 2 {
		t.Fatalf("a burst of wakes inside the gap ran %d passes, want one", n-1)
	}
}

func TestLoopNeverSpinsOnAPastMoment(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var log passLog
	go Loop{Retry: 100 * time.Millisecond, Pass: func(now time.Time) time.Time { log.add(now); return now.Add(-time.Second) }}.Run(ctx)
	time.Sleep(250 * time.Millisecond)
	if n := log.count(); n > 4 {
		t.Fatalf("a pass that stays due ran %d times in 250ms", n)
	}
}
