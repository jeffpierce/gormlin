package cef

// consoleLogAttrs keeps the INFO counter strictly host-authored.
// The separate browser DEBUG event labels page fields as untrusted data.
func consoleLogAttrs(_ ConsoleMessage) []any {
	return []any{"event_code", "cef.page_console", "host_log_level", "info", "event_count", 1}
}
