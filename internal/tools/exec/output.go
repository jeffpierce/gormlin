package exec

import (
	"fmt"
	"strings"
)

// These limits are ported from the reference exec_output.go. The source uses
// a 500-line/100,000-byte cap, retaining the first 50 and last 20 lines around
// an OUTPUT_TRUNCATED marker (quarry exec_output.go:12-23, :24-59).
const (
	maxOutputLines   = 500
	maxOutputBytes   = 100_000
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
	if !outputWasTruncated(text) {
		return text
	}

	lines := strings.Split(text, "\n")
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
	if totalLines == 1 && len(head) > previewPartBytes {
		tail = head[len(head)-previewPartBytes:]
	}
	if len(head) > previewPartBytes {
		head = head[:previewPartBytes]
	}
	if len(tail) > previewPartBytes {
		tail = tail[len(tail)-previewPartBytes:]
	}
	shownLines := headEnd + totalLines - tailStart
	omittedLines := max(0, totalLines-shownLines)
	omittedBytes := max(0, byteLen-len(head)-len(tail))

	var b strings.Builder
	b.WriteString(head)
	b.WriteString(fmt.Sprintf(
		"\n\n--- OUTPUT_TRUNCATED: showing the head and tail; omitted %d lines and %d bytes (%d lines, %d bytes total) ---\n"+
			"--- Use more specific commands to reduce output (add | head, filter, limit scope) ---\n\n",
		omittedLines, omittedBytes, totalLines, byteLen,
	))
	if tailStart < totalLines {
		b.WriteString(tail)
		b.WriteByte('\n')
	}
	return b.String()
}
