package systemone

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type topicSink struct {
	mu     sync.Mutex
	topics []seam.StateTopic
}

func (s *topicSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.topics = append(s.topics, topic)
}

func (s *topicSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.topics)
}

// A read answers from the held status while the next probe runs behind it, and
// the page is told when that probe finds a different status.
func TestStatusAnswersFromTheHeldStatusAndPushesWhenItMoves(t *testing.T) {
	f := &fakeOllama{version: "0.40.16", digest: "sha256:" + pinnedHex, vram: -1, status: 200}
	c := clientFor(t, f)
	bound, err := c.capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c = bound
	sink := &topicSink{}
	c.SetStateChangeSink(sink)
	if first := c.Status(context.Background()); !first.Ready {
		t.Fatalf("first status = %+v, want ready", first)
	}
	f.mu.Lock()
	f.digest = "" // the operator removed the decision model
	f.mu.Unlock()
	if held := c.Status(context.Background()); !held.Ready || sink.count() != 0 {
		t.Fatalf("a fresh ready status was probed again: %+v, pushes %d", held, sink.count())
	}
	c.mu.Lock()
	c.held.at = time.Now().Add(-statusFresh)
	c.mu.Unlock()
	if stale := c.Status(context.Background()); !stale.Ready {
		t.Fatalf("the stale read waited for the probe: %+v", stale)
	}
	deadline := time.Now().Add(5 * time.Second)
	for sink.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if sink.count() != 1 || sink.topics[0] != seam.StateTopicRoutingAuto {
		t.Fatalf("pushes = %v, want one %s", sink.topics, seam.StateTopicRoutingAuto)
	}
	if now := c.Status(context.Background()); now.Ready || now.Cause != routing.DeciderModelAbsent {
		t.Fatalf("status after the push = %+v, want %s", now, routing.DeciderModelAbsent)
	}
}
