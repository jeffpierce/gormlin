package diag

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

// stateSinkRef holds the sink without a lock, so changed() is safe while the ring's mutex is held.
type stateSinkRef struct{ ref atomic.Pointer[stateSinkBox] }

// SetStateChangeSink gives the ring the sink the host diagnostics view is pushed through.
func (r *Ring) SetStateChangeSink(sink seam.StateChangeSink) {
	r.sink.ref.Store(&stateSinkBox{sink: sink})
}

// changed reports a new warning or error row: the unseen counts and the recent list both move with it.
func (r *Ring) changed() {
	if box := r.sink.ref.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicDiagnostics, seam.StateScopeGlobal, 0)
	}
}
