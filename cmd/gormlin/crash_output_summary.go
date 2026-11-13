package main

import (
	"strings"
)

const maxCrashSummaryValue = 300

// crashSummary is the bounded part of a Go runtime crash that a receipt
// repeats. The full text, every goroutine included, stays in the archive.
type crashSummary struct {
	crashed                          bool
	kind, message, goroutine, frame  string
	location, head                   string
	sessionID, pid, version, started string
	bytes                            int
}

// summarizeCrashOutput reads the header crash_output.go wrote and the runtime
// text after it. Only a non-blank body counts as a crash.
func summarizeCrashOutput(text string) crashSummary {
	summary := crashSummary{bytes: len(text)}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	body := lines
	if len(lines) > 0 && strings.HasPrefix(lines[0], crashHeaderPrefix) {
		for _, field := range strings.Fields(strings.TrimPrefix(lines[0], crashHeaderPrefix)) {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			switch key {
			case "session_id":
				summary.sessionID = value
			case "pid":
				summary.pid = value
			case "version":
				summary.version = value
			case "started":
				summary.started = value
			}
		}
		body = lines[1:]
	}
	// Chromium also writes its log lines to the redirected stderr; only Go
	// runtime trace output counts as a crash, and the receipt starts there.
	start := runtimeTraceStart(body)
	if start < 0 {
		return summary
	}
	body = body[start:]
	summary.head = crashHead(body)
	// Only the first goroutine block is the one that failed.
	inGoroutine, firstFrame := false, ""
	for i, raw := range body {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		summary.crashed = true
		switch {
		case strings.HasPrefix(line, "goroutine "):
			if summary.goroutine != "" {
				inGoroutine = false
				continue
			}
			summary.goroutine = boundCrashValue(line)
			inGoroutine = true
		case summary.goroutine == "":
			// "unexpected fault address" precedes "fatal error: fault"; the
			// panic or fatal line is the cause the receipt should name.
			kind, message := crashKind(line)
			if summary.kind == "" || (namedCrashKind(kind) && !namedCrashKind(summary.kind)) {
				summary.kind, summary.message = kind, message
			}
		case inGoroutine && !strings.HasPrefix(raw, "\t") && !strings.HasPrefix(line, "created by "):
			if firstFrame == "" {
				firstFrame = line
			}
			if summary.frame == "" && !runtimeFrame(line) {
				summary.frame = boundCrashValue(line)
				if i+1 < len(body) && strings.HasPrefix(body[i+1], "\t") {
					summary.location = boundCrashValue(strings.TrimSpace(body[i+1]))
				}
			}
		}
	}
	if summary.crashed && summary.kind == "" {
		summary.kind = "runtime_output"
		// Go mirrors a fatal error's stacks to the crash file but not always
		// its "fatal error:" line; the throwing frame still names the class.
		if message := runtimeFatalMessage(firstFrame); message != "" {
			summary.kind, summary.message = "fatal_error", message
		}
	}
	return summary
}

func runtimeFatalMessage(frame string) string {
	switch {
	case strings.HasPrefix(frame, "internal/runtime/maps.fatal"):
		return "concurrent map access (a map was written while another goroutine read, iterated or wrote it)"
	case strings.HasPrefix(frame, "sync.fatal"), strings.HasPrefix(frame, "internal/sync.fatal"):
		return "sync primitive misuse (for example, unlock of an unlocked mutex)"
	case strings.HasPrefix(frame, "runtime.fatal"), strings.HasPrefix(frame, "runtime.throw"):
		return "Go runtime fatal error at " + boundCrashValue(frame) + "; its message line went to stderr only"
	}
	return ""
}

// runtimeTraceStart is the index of the first line Go's runtime prints when a
// process dies, or -1 when the text holds none (Chromium log lines only).
func runtimeTraceStart(lines []string) int {
	for i, raw := range lines {
		if runtimeTraceLine(raw) {
			return i
		}
	}
	return -1
}

// runtimeTraceLine reports whether a line is one Go's runtime prints first
// when a process dies.
func runtimeTraceLine(raw string) bool {
	line := strings.TrimSpace(raw)
	for _, prefix := range []string{"goroutine ", "panic: ", "fatal error: ", "runtime: ", "unexpected fault address", "SIG", "Exception 0x"} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func namedCrashKind(kind string) bool { return kind == "panic" || kind == "fatal_error" }

func crashKind(line string) (string, string) {
	for _, prefix := range []struct{ text, kind string }{
		{"panic: ", "panic"}, {"fatal error: ", "fatal_error"}, {"runtime: ", "runtime_error"},
	} {
		if strings.HasPrefix(line, prefix.text) {
			return prefix.kind, redactCrashMessage(strings.TrimPrefix(line, prefix.text))
		}
	}
	if strings.HasPrefix(line, "SIG") || strings.HasPrefix(line, "Exception ") {
		return "signal", redactCrashMessage(line)
	}
	return "runtime_output", redactCrashMessage(line)
}

// runtimeFrame skips the runtime's own panic/throw machinery so the frame
// named in the receipt is the Gormlin or library code that failed.
func runtimeFrame(line string) bool {
	for _, prefix := range []string{"runtime.", "internal/runtime/", "panic(", "sync.fatal", "internal/sync."} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// redactCrashMessage keeps a panic value out of the receipt when it carries
// credential-shaped text; the archived file still holds it for the operator.
func redactCrashMessage(message string) string {
	if credentialShaped(message) {
		return crashWithheld
	}
	return boundCrashValue(message)
}

const (
	crashWithheld  = "[withheld: credential-shaped text; read the archived crash file]"
	crashHeadLines = 12
	crashHeadMax   = 1200
)

func credentialShaped(message string) bool {
	lower := strings.ToLower(message)
	for _, marker := range []string{"bearer ", "authorization", "api_key", "apikey", "x-api-key", "sk-", "secret", "password", "token="} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// crashHead is the first non-blank trace lines joined with " | ", bounded.
func crashHead(body []string) string {
	var kept []string
	for _, raw := range body {
		if line := strings.TrimSpace(raw); line != "" {
			kept = append(kept, line)
			if len(kept) == crashHeadLines {
				break
			}
		}
	}
	head := strings.Join(kept, " | ")
	if credentialShaped(head) {
		return crashWithheld
	}
	if runes := []rune(head); len(runes) > crashHeadMax {
		return string(runes[:crashHeadMax-1]) + "…"
	}
	return head
}

func boundCrashValue(value string) string {
	runes := []rune(value)
	if len(runes) <= maxCrashSummaryValue {
		return value
	}
	return string(runes[:maxCrashSummaryValue-1]) + "…"
}
