package runartifacts

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type countingSink struct {
	mu     sync.Mutex
	pushes map[seam.StateTopic]int
}

func (c *countingSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pushes[topic]++
}

func (c *countingSink) count(topic seam.StateTopic) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pushes[topic]
}

// Evidence changes of many runs inside one gap share one DAG marker, and every
// run's change count moves.
func TestEvidenceChangesShareOnePush(t *testing.T) {
	s := &Store{mem: newMemory()}
	sink := &countingSink{pushes: map[seam.StateTopic]int{}}
	s.SetStateChangeSink(sink)
	for i := 0; i < 50; i++ {
		s.evidenceChanged(seam.OpaqueID(fmt.Sprintf("run-%d", i)))
	}
	deadline := time.Now().Add(5 * time.Second)
	for sink.count(seam.StateTopicDAG) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(2 * evidencePushGap)
	if got := sink.count(seam.StateTopicDAG); got != 1 {
		t.Fatalf("50 runs' evidence changes pushed %d markers, want 1", got)
	}
	if s.evidenceGeneration("run-0") != 1 || s.evidenceGeneration("run-49") != 1 {
		t.Fatal("a run's change count did not move")
	}
	s.openChanged("run-0")
	if s.evidenceGeneration("run-0") != 2 || sink.count(seam.StateTopicDAG) != 1 {
		t.Fatal("an Open receipt must move the count without a push")
	}
}
