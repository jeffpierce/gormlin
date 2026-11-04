package sso

import "github.com/jeffpierce/gormlin/internal/seam"

type stateSinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the authority the sink its sign-in state is pushed through.
func (a *Authority) SetStateChangeSink(sink seam.StateChangeSink) {
	a.sink.Store(&stateSinkBox{sink: sink})
}

// changed reports that what the Secure browsing page shows moved: a sign-in started, completed or failed, the
// session ended or was restored, or the failure cause changed. It takes no lock, so it is safe under a.mu.
func (a *Authority) changed() {
	if box := a.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicSecureBrowsing, seam.StateScopeGlobal, 0)
	}
}
