package joboutput

import (
	"context"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reading a page starting inside a UTF-16 credential must use retained
// stream context before slicing. The core test forces the bounded path even
// on a small capture, then verifies raw reads retain their original bytes.
func TestWindowsTextProjectionMasksBeforeSlicingAndPreservesOtherStream(t *testing.T) {
	windowedRedaction(t)
	const text = "wide \U0001f680 Authorization: Bearer thisisasyntheticfixtureonly\r\n"
	var raw []byte
	for _, unit := range utf16.Encode([]rune(text)) {
		raw = append(raw, byte(unit), byte(unit>>8))
	}
	const ordinary = "first\x00second\x00"
	r := newCaptureRig(t)
	const split = 17
	target := r.writeClosed([]piece{
		{seam.JobStdout, raw[:split]}, {seam.JobStderr, []byte(ordinary)}, {seam.JobStdout, raw[split:]},
	})
	ctx := context.Background()
	want, count := diag.RedactTextPreservingLength(text)
	if count != 1 || !strings.Contains(want, "***") {
		t.Fatal("fixture was not recognized by the credential redactor")
	}
	var stdout, stderr strings.Builder
	var cursor, masked int64
	for {
		page, err := r.out.Read(ctx, seam.JobOutputQuery{JobTarget: target, Cursor: cursor, MaxBytes: 7, DecodeWindowsText: true})
		if err != nil {
			t.Fatal(err)
		}
		masked += page.RedactedBytes
		for _, part := range page.Parts {
			if part.Gap || part.Start != cursor {
				t.Fatalf("invalid source extent: %+v at %d", part, cursor)
			}
			cursor = part.End
			switch part.Source {
			case seam.JobStdout:
				stdout.Write(part.Data)
			case seam.JobStderr:
				stderr.Write(part.Data)
			}
		}
		if cursor != page.NextCursor {
			t.Fatalf("cursor=%d, want %d", page.NextCursor, cursor)
		}
		if !page.HasMore {
			break
		}
	}
	if stdout.String() != want || stderr.String() != ordinary || cursor != int64(len(raw)+len(ordinary)) ||
		masked != 2*int64(strings.Count(want, "*")) {
		t.Fatalf("projected stdout=%q stderr=%q cursor=%d masked=%d", stdout.String(), stderr.String(), cursor, masked)
	}
	if got := pageText(t, r.out, target, 0, seam.JobOutputQueryBytes); got != string(raw[:split])+ordinary+string(raw[split:]) {
		t.Fatal("raw reader no longer returns original evidence")
	}
}
