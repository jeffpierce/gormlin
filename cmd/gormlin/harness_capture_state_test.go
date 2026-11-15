package main

import "testing"

func TestHarnessCaptureStateToken(t *testing.T) {
	p := &harnessSecureProbe{}
	if _, cause := p.begin(); cause != "secure_probe_unwired" {
		t.Fatal(cause)
	}
	changed := make(chan struct{})
	state := harnessCaptureState{changed: changed}
	p.Set(func() harnessCaptureState { return state })
	valid, cause := p.begin()
	if cause != "" || !valid() {
		t.Fatal("stable state rejected")
	}
	// A secure session opened and closed; current state is clear but its
	// original channel remains closed, so no pixels from that interval escape.
	close(changed)
	state.changed = make(chan struct{})
	if valid() {
		t.Fatal("secure open/close interval accepted")
	}
	valid, cause = p.begin()
	if cause != "" {
		t.Fatal(cause)
	}
	p.Set(func() harnessCaptureState { return state })
	if valid() {
		t.Fatal("replaced profile probe accepted")
	}
	state.blocked = true
	if _, cause = p.begin(); cause != "secure_tab_capture_refused" {
		t.Fatal(cause)
	}
}
