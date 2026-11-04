package computeruse

import (
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type computerSink struct{ moved atomic.Int32 }

func (c *computerSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic == seam.StateTopicComputerUse && scope == seam.StateScopeGlobal {
		c.moved.Add(1)
	}
}

// The status the page shows is pushed through the service's sink; a service with no sink reports nothing and does not fail.
func TestStateChangeReachesTheSink(t *testing.T) {
	s := &Service{}
	s.stateChanged() // no sink yet
	sink := &computerSink{}
	s.SetStateChangeSink(sink)
	s.stateChanged()
	if sink.moved.Load() != 1 {
		t.Fatalf("pushes = %d, want 1", sink.moved.Load())
	}
}
