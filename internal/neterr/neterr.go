// Package neterr names Chromium net error codes for operator- and agent-facing
// text. It is the one table both the web fetch tool and the Browser surface's
// load-error strip use.
package neterr

import "fmt"

// Aborted is ERR_ABORTED: a navigation cancelled before it committed (Stop,
// a replacing navigation, a suppressed error-page retry). The committed page
// stays in place.
const Aborted = -3

// names covers the Chromium net errors an operator or agent can act on; any
// other code is reported by number alone.
var names = map[int]string{
	-2: "ERR_FAILED", -3: "ERR_ABORTED", -6: "ERR_FILE_NOT_FOUND", -7: "ERR_TIMED_OUT",
	-20: "ERR_BLOCKED_BY_CLIENT", -21: "ERR_NETWORK_CHANGED",
	-100: "ERR_CONNECTION_CLOSED", -101: "ERR_CONNECTION_RESET", -102: "ERR_CONNECTION_REFUSED",
	-105: "ERR_NAME_NOT_RESOLVED", -106: "ERR_INTERNET_DISCONNECTED", -109: "ERR_ADDRESS_UNREACHABLE",
	-118: "ERR_CONNECTION_TIMED_OUT", -137: "ERR_NAME_RESOLUTION_FAILED",
	-200: "ERR_CERT_COMMON_NAME_INVALID", -201: "ERR_CERT_DATE_INVALID", -202: "ERR_CERT_AUTHORITY_INVALID",
	-310: "ERR_TOO_MANY_REDIRECTS", -324: "ERR_EMPTY_RESPONSE", -501: "ERR_INSECURE_RESPONSE",
}

// Text is "ERR_CONNECTION_REFUSED (-102)" for a named code and "net error N"
// for any other.
func Text(code int) string {
	if name, ok := names[code]; ok {
		return fmt.Sprintf("%s (%d)", name, code)
	}
	return fmt.Sprintf("net error %d", code)
}
