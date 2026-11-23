package diag

// The next boot reads a few records of this session to report how it ended
// (previous_session.go): which process was the window owner, whether it shut
// down, asked to restart or failed to boot, and which browser input dispatch
// was open when a native call killed the process. Those are the only evidence
// a crash leaves, so they are written at every level, WARN default included.
// Every other receipt follows the level floor (whether receipts get their own
// audit file is parked, gormlin:155 #3). The set is small and fixed: boot and
// shutdown lines a few times per session, and one pair per browser input.
var crashEvidenceMessages = map[string]bool{
	"boot receipt":          true,
	"window receipt":        true,
	"shutdown receipt":      true,
	"app.restart.requested": true,
	"app.restart.declined":  true,
	"boot failed":           true,
	"boot cancelled":        true,
	InputDispatchingMessage: true,
	InputDispatchedMessage:  true,
}

// CrashEvidence reports whether a record message is one the next boot needs.
func CrashEvidence(message string) bool { return crashEvidenceMessages[message] }
