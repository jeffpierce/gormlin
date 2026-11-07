package ms365mcp

import (
	"bytes"
	"testing"
)

// A helper stream that fits is not marked over; one byte past maxCaptured is, and the capture keeps the first
// maxCaptured bytes. Before, the capture dropped the rest silently and causes built from it never said so.
func TestCappedMarksOverflowAtTheBound(t *testing.T) {
	var exact capped
	_, _ = exact.Write(bytes.Repeat([]byte("a"), maxCaptured))
	if exact.over || exact.buf.Len() != maxCaptured {
		t.Fatalf("exact fit: over=%v len=%d, want over=false len=%d", exact.over, exact.buf.Len(), maxCaptured)
	}
	var past capped
	_, _ = past.Write(bytes.Repeat([]byte("a"), maxCaptured-1))
	_, _ = past.Write([]byte("bc"))
	if !past.over || past.buf.Len() != maxCaptured {
		t.Fatalf("one past: over=%v len=%d, want over=true len=%d", past.over, past.buf.Len(), maxCaptured)
	}
	if note := (childResult{truncated: true}).overflowNote(); note == "" {
		t.Fatal("a truncated result has no overflow note for its cause")
	}
}
