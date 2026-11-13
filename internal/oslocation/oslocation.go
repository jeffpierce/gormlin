// Package oslocation asks the operating system whether it will give Gormlin's
// browser the computer's location. Chromium reads page positions from the same
// system service (Windows location, the desktop location portal on Linux), so
// when the system will refuse, a site's location prompt can say so instead of
// the site failing after Allow with no reason given.
package oslocation

// State is the operating system's answer for this application.
type State string

const (
	// Available: the system will give a position, or will ask the person itself.
	Available State = "available"
	// Off: location is switched off for this application in the system's settings.
	Off State = "off"
	// NoService: no location service for applications is running or installed.
	NoService State = "no_service"
	// Unknown: the system could not be asked; Cause says why.
	Unknown State = "unknown"
)

// Access is one answer. Cause names what the system reported, for the log.
// Settings is true when OpenSettings can show the page that changes it.
type Access struct {
	State    State
	Cause    string
	Settings bool
}
