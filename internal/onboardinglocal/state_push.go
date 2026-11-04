package onboardinglocal

import "github.com/jeffpierce/gormlin/internal/seam"

type stateSinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the manager the sink local model operation changes are pushed through.
func (m *Manager) SetStateChangeSink(sink seam.StateChangeSink) {
	m.sink.Store(&stateSinkBox{sink: sink})
}

// changed reports that an operation's view moved (status, progress, stage or target). Every mutation of an
// operation's view passes one of its call sites; it takes no lock, so it is safe under m.mu.
func (m *Manager) changed(operationID string) {
	if box := m.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicLocalModels, operationID, 0)
	}
}
