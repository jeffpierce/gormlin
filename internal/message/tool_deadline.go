package message

// toolOwnsExecutionDeadline identifies families whose handler owns the
// per-call deadline. The exec family applies timeout_seconds (or its default)
// inside tools/exec; an outer registry timeout would truncate that contract.
func toolOwnsExecutionDeadline(name string) bool {
	return name == "exec" || len(name) > len("exec.") && name[:len("exec.")] == "exec."
}
