package ms365mcp

import "github.com/jeffpierce/gormlin/internal/seam"

type sinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the manager the sink a settled sign-in is pushed
// through.
func (m *Manager) SetStateChangeSink(sink seam.StateChangeSink) {
	m.sink.Store(&sinkBox{sink: sink})
}

// signInSettled tells the page that the browser sign-in ended (signed in,
// failed or cancelled), so the Microsoft 365 panel reads the status once. Every
// other state change is the reply to the page's own action. It is called after
// the manager's lock is released.
func (m *Manager) signInSettled() {
	if box := m.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicMS365, seam.StateScopeGlobal, 0)
	}
}
