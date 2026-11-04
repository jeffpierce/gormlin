package cef

import (
	"regexp"
	"strings"
)

var consoleTagPattern = regexp.MustCompile(`^[a-z][a-z0-9_.\-\[\]]{0,63}$`)

// consoleLogAttrs describes a page console message without its text: the script
// source (query stripped, bounded), the line, and the message's leading token when it
// is one of our own dotted event names (for example "bridge.client.unparsed"). Page
// text is never logged; a message that does not start with such a token logs no tag.
func consoleLogAttrs(c ConsoleMessage) []any {
	source := c.Source
	if i := strings.IndexAny(source, "?#"); i >= 0 {
		source = source[:i]
	}
	if len(source) > 120 {
		source = source[len(source)-120:]
	}
	tag := ""
	if first, _, _ := strings.Cut(strings.TrimSpace(c.Message), " "); consoleTagPattern.MatchString(first) {
		tag = first
	}
	return []any{"source", source, "line", c.Line, "tag", tag}
}
