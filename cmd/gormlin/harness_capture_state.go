package main

import "sync/atomic"

// The retained session-change channel catches secure open-and-close cycles,
// not just tabs that remain open at the second observation.
type harnessCaptureState struct {
	blocked           bool
	changed           <-chan struct{}
	privateBlockedTab string
	privateChangedTab string
	privateRevision   uint64
}

func (p *harnessSecureProbe) beginPrivate() (func() (string, string), string) {
	if p == nil {
		return nil, ""
	}
	probe := p.probe.Load()
	if probe == nil {
		return nil, ""
	}
	before := (*probe)()
	return func() (string, string) {
		after := (*probe)()
		if before.privateRevision != after.privateRevision {
			return after.privateChangedTab, "private_agent_access_changed"
		}
		return "", ""
	}, before.privateBlockedTab
}

type harnessSecureProbe struct {
	probe atomic.Pointer[func() harnessCaptureState]
}

func (p *harnessSecureProbe) Set(read func() harnessCaptureState) { p.probe.Store(&read) }

func (p *harnessSecureProbe) begin() (func() bool, string) {
	if p == nil {
		return nil, "secure_probe_unwired"
	}
	probe := p.probe.Load()
	if probe == nil {
		return nil, "secure_probe_unwired"
	}
	before := (*probe)()
	if before.blocked {
		return nil, "secure_tab_capture_refused"
	}
	return func() bool {
		if p.probe.Load() != probe {
			return false
		}
		select {
		case <-before.changed:
			return false
		default:
		}
		after := (*probe)()
		return p.probe.Load() == probe && !after.blocked && before.changed == after.changed
	}, ""
}
