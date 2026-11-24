// Package toolprogress carries invocation-local notes from tools to stream owners.
package toolprogress

import (
	"context"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// Sample without waiting a full display interval for the first note.
	SampleInterval = 100 * time.Millisecond
	Interval       = time.Second
	maxNoteBytes   = 256
)

type mailboxKey struct{}

var closedNote string

// Mailbox holds one pending note. The stream owner alone calls Take.
type Mailbox struct {
	pending atomic.Pointer[string]
	last    string
	next    time.Time
}

// Bind attaches a fresh, invocation-owned mailbox to the handler context.
func Bind(ctx context.Context, mailbox *Mailbox) context.Context {
	return context.WithValue(ctx, mailboxKey{}, mailbox)
}

// Forward preserves the mailbox when a host merges contexts using a new parent.
func Forward(ctx, invocation context.Context) context.Context {
	if mailbox, _ := invocation.Value(mailboxKey{}).(*Mailbox); mailbox != nil {
		return Bind(ctx, mailbox)
	}
	return ctx
}

// Report offers a short, host-authored status line for the tool invocation
// that owns ctx. Use fixed labels and counts. Notes are visible to the operator
// and may be journaled, so keep log lines, arguments and sensitive data out.
// The call never waits for delivery. It keeps at most 256 UTF-8 bytes and
// replaces the pending note. Concurrent offers may be dropped. The stream
// owner samples at most one distinct note a second and discards pending
// notes at Stop or completion. Calls without a binding are no-ops.
func Report(ctx context.Context, note string) {
	mailbox, _ := ctx.Value(mailboxKey{}).(*Mailbox)
	if mailbox == nil || ctx.Err() != nil {
		return
	}
	pending := mailbox.pending.Load()
	if pending == &closedNote {
		return
	}
	note = strings.TrimSpace(strings.ToValidUTF8(note[:min(len(note), maxNoteBytes)], ""))
	if note == "" || (pending != nil && *pending == note) {
		return
	}
	note = strings.Clone(note)
	mailbox.pending.CompareAndSwap(pending, &note)
}

// Take admits at most one distinct note per interval. now must be the owner’s
// current time, as a tick may have waited behind another stream event.
func (m *Mailbox) Take(ctx context.Context, now time.Time) string {
	if ctx.Err() != nil || now.Before(m.next) {
		return ""
	}
	pending := m.pending.Load()
	if pending == nil || pending == &closedNote || !m.pending.CompareAndSwap(pending, nil) {
		return ""
	}
	if *pending == m.last || ctx.Err() != nil {
		return ""
	}
	m.last, m.next = *pending, now.Add(Interval)
	return *pending
}

// Close discards any pending note and permanently rejects new offers.
func (m *Mailbox) Close() {
	m.pending.Store(&closedNote)
}
