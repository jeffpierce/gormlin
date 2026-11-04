package diag

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// A poll gate keeps an idle window's repeated reads from filling the log. Every
// routine read the page repeats (notice list, frames, DAG, review, inbox) logs the
// same lines each time: receive, enqueue, dequeue, job start/settle, and the CEF
// dispatch of the reply. The gate holds those admitted Info/Debug lines for one
// read, then compares a digest of the reply with the previous reply to the same
// request. A changed (or first) reply releases the held lines plus one
// "poll.changed" record that counts the identical reads suppressed since the last
// release; an identical reply drops them and only counts. Warnings, errors and
// receipts never pass through the gate.
const (
	// PollChangedMessage is the record released ahead of a changed poll's lines.
	PollChangedMessage = "poll.changed"

	pollSettledMessage = "job.settled"
	pollBeginLimit     = time.Minute
	pollLinger         = 5 * time.Second
	pollMaxHeld        = 64
	pollMaxSeen        = 4096
)

type pollMode int

const (
	pollBuffering pollMode = iota
	pollReleasing
	pollDropping
)

type heldRecord struct {
	handler *Handler
	ctx     context.Context
	record  slog.Record
}

type pollRun struct {
	key, label string
	began      time.Time
	decided    time.Time
	mode       pollMode
	held       []heldRecord
}

type pollSeen struct {
	digest     uint64
	suppressed int
	at         time.Time
}

type pollGate struct {
	mu   sync.Mutex
	runs map[string]*pollRun
	seen map[string]*pollSeen
}

var polls = &pollGate{runs: map[string]*pollRun{}, seen: map[string]*pollSeen{}}

// BeginPoll starts holding the log lines of one read. key identifies the exact
// request (schema plus a hash of its payload) and label is the readable schema.
func BeginPoll(correlationID, key, label string) {
	if correlationID == "" {
		return
	}
	now := time.Now()
	polls.mu.Lock()
	polls.sweepLocked(now)
	polls.runs[correlationID] = &pollRun{key: key, label: label, began: now}
	polls.mu.Unlock()
}

// DecidePoll records the digest of the read's reply and releases or drops the
// held lines. It returns true when the lines were suppressed as identical.
func DecidePoll(correlationID string, digest uint64) bool {
	polls.mu.Lock()
	run := polls.runs[correlationID]
	if run == nil || run.mode != pollBuffering {
		polls.mu.Unlock()
		return false
	}
	now := time.Now()
	run.decided = now
	seen := polls.seen[run.key]
	if seen != nil && seen.digest == digest {
		seen.suppressed++
		seen.at = now
		run.mode, run.held = pollDropping, nil
		polls.mu.Unlock()
		return true
	}
	suppressed := 0
	if seen != nil {
		suppressed = seen.suppressed
	}
	polls.seen[run.key] = &pollSeen{digest: digest, at: now}
	held := polls.releaseLocked(run)
	polls.mu.Unlock()
	emitHeld(run, held, suppressed)
	return false
}

// PolledCorrelation returns the correlation id carried by a page message when
// that read is being held, so a CEF dispatch of its reply can be attributed.
func PolledCorrelation(message string) string {
	const marker = `"correlation_id":"`
	head := message
	if len(head) > 512 {
		head = head[:512]
	}
	i := strings.Index(head, marker)
	if i < 0 {
		return ""
	}
	rest := head[i+len(marker):]
	end := strings.IndexByte(rest, '"')
	if end <= 0 {
		return ""
	}
	id := rest[:end]
	polls.mu.Lock()
	_, ok := polls.runs[id]
	polls.mu.Unlock()
	if !ok {
		return ""
	}
	return id
}

type pollCorrelationKey struct{}

// WithCorrelation returns ctx carrying a read's correlation id for dispatch logs.
func WithCorrelation(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, pollCorrelationKey{}, id)
}

// CorrelationAttrs returns the correlation_id attribute pair for a log call, or nil.
func CorrelationAttrs(ctx context.Context) []any {
	if ctx == nil {
		return nil
	}
	if id, _ := ctx.Value(pollCorrelationKey{}).(string); id != "" {
		return []any{"correlation_id", id}
	}
	return nil
}

// hold consumes a record that belongs to a held read. It reports whether the
// record was taken (buffered or dropped); false means forward it normally.
func (g *pollGate) hold(h *Handler, ctx context.Context, r slog.Record, id string) bool {
	g.mu.Lock()
	run := g.runs[id]
	if run == nil {
		g.mu.Unlock()
		return false
	}
	switch run.mode {
	case pollDropping:
		g.mu.Unlock()
		return true
	case pollReleasing:
		g.mu.Unlock()
		return false
	}
	if r.Message == pollSettledMessage || len(run.held) >= pollMaxHeld {
		// The read never produced a comparable reply, or is unusually chatty:
		// keep the record exact rather than guess it was identical.
		held := g.releaseLocked(run)
		run.decided = time.Now()
		g.mu.Unlock()
		emitHeld(run, held, 0)
		return false
	}
	run.held = append(run.held, heldRecord{handler: h, ctx: ctx, record: r.Clone()})
	g.mu.Unlock()
	return true
}

func (g *pollGate) releaseLocked(run *pollRun) []heldRecord {
	held := run.held
	run.mode, run.held = pollReleasing, nil
	return held
}

func emitHeld(run *pollRun, held []heldRecord, suppressed int) {
	if len(held) == 0 {
		return
	}
	first := held[0]
	note := slog.NewRecord(time.Now(), slog.LevelInfo, PollChangedMessage, 0)
	note.AddAttrs(slog.String(AttrModule, "bridge"), slog.String("schema", run.label),
		slog.String("poll_key", run.key), slog.Int("suppressed_identical", suppressed))
	_ = first.handler.forward(first.ctx, note)
	for _, item := range held {
		_ = item.handler.forward(item.ctx, item.record)
	}
}

func (g *pollGate) sweepLocked(now time.Time) {
	for id, run := range g.runs {
		if run.decided.IsZero() && now.Sub(run.began) > pollBeginLimit ||
			!run.decided.IsZero() && now.Sub(run.decided) > pollLinger {
			delete(g.runs, id)
		}
	}
	if len(g.seen) > pollMaxSeen {
		for key, seen := range g.seen {
			if now.Sub(seen.at) > pollBeginLimit {
				delete(g.seen, key)
			}
		}
	}
}
