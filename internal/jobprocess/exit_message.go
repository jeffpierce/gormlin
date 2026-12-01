package jobprocess

import "regexp"

// messageInsert matches the unfilled inserts FormatMessage leaves in a message
// when it is called with FORMAT_MESSAGE_IGNORE_INSERTS: printf-style ones in
// ntdll's NTSTATUS texts ("0x%p", "%s", "%hs") and numbered ones in system
// texts ("%1", "%2!s!"). The exit code carries none of their values.
var messageInsert = regexp.MustCompile(`(?:0x)?%(?:[0-9]+(?:![^!]*!)?|[-#0+]*[0-9]*(?:ll|I64|[lhw])?[a-zA-Z])`)

// fillInserts replaces every unfilled insert with a neutral word so the
// message reads as a sentence: "0x%p" becomes "<address>", anything else
// "<value>". The values are not known at the exit-census decision point.
func fillInserts(message string) string {
	return messageInsert.ReplaceAllStringFunc(message, func(m string) string {
		if m == "0x%p" || m == "%p" {
			return "<address>"
		}
		return "<value>"
	})
}
