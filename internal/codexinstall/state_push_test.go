package codexinstall

import (
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type installSink struct{ moved atomic.Int32 }

func (i *installSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicCodexInstall {
		i.moved.Add(1)
	}
}

// Each update of the retained install observation is pushed, so the panel is not polled while an install runs.
func TestInstallObservationChangesArePushed(t *testing.T) {
	s := &Service{}
	sink := &installSink{}
	s.SetStateChangeSink(sink)
	op := &operation{}
	s.setExit(op, 1)
	s.recordWaitFailure(op, nil)
	if sink.moved.Load() != 2 {
		t.Fatalf("pushes = %d, want 2", sink.moved.Load())
	}
}
