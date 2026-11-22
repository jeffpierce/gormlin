package goals

// PreviousExit is what the boot knows about how the previous window session
// of this profile ended, read from its log records (cmd/gormlin
// reportPreviousSession). Known is false when no ended window session was
// found or the log was unreadable; the boot goal sweep then applies the crash
// rule exactly as before.
type PreviousExit struct {
	Known bool
	// Clean: that session wrote an orderly end (shutdown-diag receipt, or an
	// undeclined app.restart.requested quit).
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
