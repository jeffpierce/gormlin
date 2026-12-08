package exec

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// What one stream of a command puts in the tool result. Past either limit the
// result carries the first 50 and last 20 lines around an OUTPUT_TRUNCATED
// marker, and the whole text is retained for paging (output_retention.go).
// The byte limit was 100,000, ported from the reference exec_output.go; it is
// 32 KiB by ruling gormlin:274, nearer what other harnesses hand a model
// (Claude Code 30,000 characters, opencode 50 KiB, Codex 10 KiB).
const (
	maxOutputLines   = 500
	maxOutputBytes   = 32 << 10
	previewHeadLines = 50
	previewTailLines = 20
)

func outputWasTruncated(text string) bool {
	if len(text) > maxOutputBytes {
		return true
	}
	return len(strings.Split(text, "\n")) > maxOutputLines
}

// truncateOutput returns text unchanged within both limits. Otherwise it keeps
// a bounded head and tail and records the original line and byte counts.
func truncateOutput(text string) string {
	return truncateOutputRoute(text, "")
}

// truncateOutputRoute is truncateOutput whose marker names route, the call
// that reads the omitted lines, when there is one.
func truncateOutputRoute(text, route string) string {
	split, ok := splitPreview(text)
	if !ok {
		return text
	}
	var b strings.Builder
	b.WriteString(split.head)
	b.WriteString(fmt.Sprintf(
		"\n\n--- OUTPUT_TRUNCATED: showing the head and tail; omitted %d lines and %d bytes (%d lines, %d bytes total) ---\n",
		split.omittedLines, split.omittedBytes, split.totalLines, split.byteLen,
	))
	if route != "" {
		b.WriteString("--- Read the omitted lines with " + route + " ---\n\n")
	} else {
		b.WriteString("--- Use more specific commands to reduce output (add | head, filter, limit scope) ---\n\n")
	}
	// A single line longer than the limit has no later lines, but it has a tail.
	if split.tail != "" {
		b.WriteString(split.tail)
		b.WriteByte('\n')
	}
	return b.String()
}

// previewSplit is what a truncated preview shows of a stream: head is always a
// prefix of the text, so len(head) is where the omitted part begins.
type previewSplit struct {
	head, tail                 string
	totalLines, shownLines     int
	omittedLines, omittedBytes int
	byteLen                    int
}

func splitPreview(text string) (previewSplit, bool) {
	if !outputWasTruncated(text) {
		return previewSplit{}, false
	}

	lines := strings.Split(text, "\n")
	if last := len(lines) - 1; last > 0 && lines[last] == "" {
		lines = lines[:last] // a final line end closes the last line; it does not start another
	}
	totalLines := len(lines)
	byteLen := len(text)

	headEnd := previewHeadLines
	if headEnd > totalLines {
		headEnd = totalLines
	}
	tailStart := totalLines - previewTailLines
	if tailStart < headEnd {
		if totalLines <= previewHeadLines {
			headEnd = (totalLines + 1) / 2
		}
		tailStart = headEnd
	}
	head := strings.Join(lines[:headEnd], "\n")
	tail := strings.Join(lines[tailStart:], "\n")
	const previewPartBytes = (maxOutputBytes - 512) / 2
	// Byte budgets cut on character boundaries: a split character would show
	// as U+FFFD, and the omitted cursor starts where the head stops.
	if totalLines == 1 && len(head) > previewPartBytes {
		tail = head[runeStartAtOrAfter(head, len(head)-previewPartBytes):]
	}
	if len(head) > previewPartBytes {
		head = head[:runeStartAtOrBefore(head, previewPartBytes)]
	}
	if len(tail) > previewPartBytes {
		tail = tail[runeStartAtOrAfter(tail, len(tail)-previewPartBytes):]
	}
	shownLines := headEnd + totalLines - tailStart
	return previewSplit{head: head, tail: tail, totalLines: totalLines, shownLines: shownLines,
		omittedLines: max(0, totalLines-shownLines), omittedBytes: max(0, byteLen-len(head)-len(tail)), byteLen: byteLen}, true
}

// runeStartAtOrBefore is the last character start at or before at.
func runeStartAtOrBefore(text string, at int) int {
	for at > 0 && at < len(text) && !utf8.RuneStart(text[at]) {
		at--
	}
	return at
}

// runeStartAtOrAfter is the first character start at or after at.
func runeStartAtOrAfter(text string, at int) int {
	for at > 0 && at < len(text) && !utf8.RuneStart(text[at]) {
		at++
	}
	return at
}
