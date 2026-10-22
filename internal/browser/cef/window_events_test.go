//go:build windows || darwin || linux

package cef

import "testing"

func TestWindowBoundsObserverRetainsLatestNativeObservation(t *testing.T) {
	host := &Host{windowBounds: make(chan WindowBounds, 1)}
	host.publishWindowBounds(WindowBounds{X: 1, Y: 2, W: 900, H: 700})
	host.publishWindowBounds(WindowBounds{X: 12, Y: 24, W: 1280, H: 840, Maximized: true})
	got := <-host.WindowBoundsChanged()
	want := (WindowBounds{X: 12, Y: 24, W: 1280, H: 840, Maximized: true})
	if got != want {
		t.Fatalf("latest window bounds = %+v, want %+v", got, want)
	}
}
