package cef

// consoleLogAttrs deliberately ignores page-supplied source, line and text.
// A page can forge even a well-formed application-looking event token. These
// fields describe only the host's fixed event classification and log level.
func consoleLogAttrs(_ ConsoleMessage) []any {
	return []any{"event_code", "cef.page_console", "host_log_level", "info", "event_count", 1}
}
