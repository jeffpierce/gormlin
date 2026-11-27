package mcpclient

import (
	"regexp"
	"strings"
)

// sessionIDMarker stands in for an MCP session id in any text Gormlin writes.
// A session id is a bearer of the server's session: whoever holds it can
// speak in that session, so it is never printed, not even in an event.
const sessionIDMarker = "[mcp-session]"

// sdkSessionPatterns are the places the SDK's own errors print the session id
// (go-sdk v1.8.0 mcp/streamable.go: "(session ID: %v)", "mismatching session
// IDs %q and %q"), for when the id itself is not known to the caller.
var sdkSessionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(session ID:\s*)[^\s)]+`),
	regexp.MustCompile(`(?i)(mismatching session IDs\s*)"[^"]*"(\s*and\s*)"[^"]*"`),
	regexp.MustCompile(`(?i)(mcp-session-id\s*[:=]\s*)[^\s,;]+`),
}

// scrubSessionID removes the session id from text: the known id wherever it
// appears, then every place the SDK is known to print one.
func scrubSessionID(text, sessionID string) string {
	if sessionID != "" {
		text = strings.ReplaceAll(text, sessionID, sessionIDMarker)
	}
	text = sdkSessionPatterns[0].ReplaceAllString(text, "${1}"+sessionIDMarker)
	text = sdkSessionPatterns[1].ReplaceAllString(text, "${1}\""+sessionIDMarker+"\"${2}\""+sessionIDMarker+"\"")
	return sdkSessionPatterns[2].ReplaceAllString(text, "${1}"+sessionIDMarker)
}
