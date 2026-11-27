package message

import "regexp"

// receiptAction is the only part of a call's summary that reaches the
// call's unit event. Tool arguments stay out of diagnostics (the tool-loop
// event tests pin that), so the target is never logged here; the operator
// sees it on the tool row instead. A failed call's cause is read where the
// failure happens (tools.Failure, tools.RecordCall), not guessed here. The
// action is recorded only for product tool families whose "action" is a
// schema enum, and only when it is a plain identifier.
func receiptAction(tool, action string) string {
	switch tool {
	case "fs", "exec", "browser", "palace", "mcp", "web_search", "introspect", "computer_use",
		"jobs", "dag", "agents", "notify", "skill", "teams", "roster", "spawn_agent", "palace_message":
	default:
		return ""
	}
	if !receiptActionPattern.MatchString(action) {
		return ""
	}
	return action
}

var receiptActionPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,39}$`)
