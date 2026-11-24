package toolprogress

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMailboxCoalescesBoundsThrottlesAndCloses(t *testing.T) {
	var mailbox Mailbox
	ctx, cancel := context.WithCancel(Bind(context.Background(), &mailbox))
	defer cancel()
	now := time.Now()
	Report(ctx, "old")
	Report(ctx, strings.Repeat("界", maxNoteBytes))
	if note := mailbox.Take(ctx, now); !utf8.ValidString(note) || len(note) != 255 {
		t.Fatalf("want a bounded UTF-8 note, got %d bytes", len(note))
	}
	Report(ctx, "next")
	if note := mailbox.Take(ctx, now.Add(Interval-time.Millisecond)); note != "" {
		t.Fatalf("note bypassed throttle: %q", note)
	}
	if note := mailbox.Take(ctx, now.Add(Interval)); note != "next" {
		t.Fatalf("want newest note after throttle, got %q", note)
	}
	Report(ctx, "next")
	if note := mailbox.Take(ctx, now.Add(2*Interval)); note != "" {
		t.Fatalf("unchanged note was repeated: %q", note)
	}
	Report(ctx, "queued at stop")
	cancel()
	if note := mailbox.Take(ctx, now.Add(3*Interval)); note != "" {
		t.Fatalf("stop admitted a queued note: %q", note)
	}
	mailbox.Close()
	Report(context.WithoutCancel(ctx), "late")
	if note := mailbox.Take(context.Background(), now.Add(4*Interval)); note != "" {
		t.Fatalf("closed mailbox admitted a note: %q", note)
	}
}
