package goals

// PreviousExit is what the boot knows about how the previous window session
// of this profile ended, read from the exit marker that session wrote
// (cmd/gormlin exit_marker.go). Known is false when the marker is missing or
// unreadable; the boot goal sweep then applies the crash rule exactly as before.
type PreviousExit struct {
	Known bool
	// Clean: that session wrote an orderly end (shutdown, or an undeclined
	// app.restart.requested quit).
	Clean            bool
	RestartRequested bool
	SessionID        string
}

// cleanLabel is the previous_clean_exit value of the boot decision receipt.
func (p PreviousExit) cleanLabel() string {
	switch {
	case !p.Known:
		return "unknown"
	case p.Clean:
		return "true"
	default:
		return "false"
	}
}
