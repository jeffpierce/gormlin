package diag

import (
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type ringSink struct{ moved atomic.Int32 }

func (r *ringSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicDiagnostics {
		r.moved.Add(1)
	}
}

// A new warning or error row moves the diagnostics view the top bar's problem count reads.
func TestRingReportsEachNewRow(t *testing.T) {
	ring := NewRing()
	sink := &ringSink{}
	ring.SetStateChangeSink(sink)
	ring.Add(Entry{Level: "WARN", Message: "one"})
	ring.Add(Entry{Level: "ERROR", Message: "two"})
	if sink.moved.Load() != 2 {
		t.Fatalf("pushes = %d, want 2", sink.moved.Load())
	}
}
