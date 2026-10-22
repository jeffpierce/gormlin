//go:build windows || darwin || linux

package cef

import "errors"

var ErrStageMeasurementPending = errors.New("cef: current shell stage measurement pending")

// PresentationIdentity binds capture to one native lifetime and geometry.
// A recycled handle or NSView address alone is not enough to establish it.
type PresentationIdentity struct {
	View                          uintptr
	BrowserID                     int
	Incarnation, GeometryRevision uint64
}
