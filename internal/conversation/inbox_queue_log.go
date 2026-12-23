package conversation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The inbox queue log is one append-only JSON-lines file for the whole app,
// context/inbox_queue.jsonl in the data root, beside the context checkpoints.
// An input queued for a later turn (a message, a wake, a Discord message) gets
// a "queued" line holding what it takes to put it back after a restart; a later
// "queued" line for the same open item (an edit, a move to a rollover
// successor, a failed delivery, its conversation archived) replaces it and
// keeps its place. A "settled" line says it left the queue: delivered to the
// model, removed, cancelled, stopped or its conversation deleted. Boot puts
// every item with no settle line back in the inbox, in arrival order
// (RestoreDurableInbox): pending, or failed for review. Messages an older
// version left queued in its transcripts are not carried over: an upgrade
// starts with this file empty (docs/manual/chat.md).
//
// The settle line is written after the delivery, so a crash between the two
// replays the message and it can be delivered twice. That is deliberate: a
// single-user desktop app keeps the queue simple instead of building a
// mechanism to guard a harmless edge case (docs/manual/chat.md).
//
// An append opens the file for append and writes the line. A torn last line
// (a crash or a failed write mid-line) is skipped when the file is read, and
// the next append starts on a new line so its own line stays whole. While any
// item is open the file is only appended to; it is emptied when a read finds
// every item settled and when the last open item settles. A read that fails
// is tried again by the next call, and boot's restore is retried until one
// works (RestoreDurableInbox), so a failed read is a retried failure, logged
// where it happens with the path and cause (inbox_queue_read_log.go).
const inboxQueueFile = "context/inbox_queue.jsonl"

type inboxQueueLog struct {
	mu     sync.Mutex
	path   string
	loaded bool
	open   map[seam.OpaqueID]bool
	// replay is what the file held open when it was first read, in the order
	// the items' first lines were appended; RestoreDurableInbox takes it once
	// and sorts it by each item's saved arrival sequence.
	replay []inboxQueueLine
	// ends is why the file's settled items left the queue, from that read and
	// from the boot restore (settledBefore).
	ends map[seam.OpaqueID]string
	read inboxQueueRead
	// torn says the file may end inside a line; the next append writes a
	// newline first.
	torn bool
	// failedReads counts the reads that failed since the last one that
	// worked, with the first and last cause (inbox_queue_read_log.go).
	failedReads                   int
	firstReadCause, lastReadCause string
}

// inboxQueueRead is what the read of the file found (the failed one, until a
// read succeeds). A file that is not there yet reads as empty.
type inboxQueueRead struct {
	bytes                   int64
	lines, skipped, settled int
	elapsed                 time.Duration
	err                     error
}

// inboxQueueAt is the queue log of data root h for this process.
func (f *flightMemory) inboxQueueAt(h *homes.Homes) (*inboxQueueLog, error) {
	if h == nil || h.Files == nil {
		return nil, errors.New("conversation: the inbox queue log has no data folder")
	}
	path, err := h.Files.Path(inboxQueueFile)
	if err != nil {
		return nil, err
	}
	f.queueMu.Lock()
	defer f.queueMu.Unlock()
	if f.queues == nil {
		f.queues = make(map[string]*inboxQueueLog)
	}
	q := f.queues[path]
	if q == nil {
		q = &inboxQueueLog{path: path}
		f.queues[path] = q
	}
	return q, nil
}

func (s *Store) inboxQueue() (*inboxQueueLog, error) { return s.flight().inboxQueueAt(s.homes) }

// queued appends the queued lines of new items in one write.
func (q *inboxQueueLog) queued(lines ...inboxQueueLine) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked("enqueue")
	if err := q.appendLocked(lines...); err != nil {
		return err
	}
	for _, line := range lines {
		q.open[line.ItemID] = true
	}
	return nil
}

// requeued appends a new queued line for an item the log holds open (an
// edit, a rollover move, its conversation archived) and reports whether it
// wrote one. An item that settled meanwhile (a stop, a delivery) is not
// reopened. When the file could not be read the open set is unknown and the
// line is written.
func (q *inboxQueueLog) requeued(line inboxQueueLine) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked("requeue")
	if !q.open[line.ItemID] && q.read.err == nil {
		return false, nil
	}
	if err := q.appendLocked(line); err != nil {
		return false, err
	}
	q.open[line.ItemID] = true
	return true, nil
}

// settled appends the settle line of an item the log holds open and reports
// whether it wrote one; when the file could not be read the line is written.
// The last open item settling empties the file; a failure to empty it is
// logged and leaves the settle line in place, so the item stays settled
// either way.
func (q *inboxQueueLog) settled(item seam.OpaqueID, cause string) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked("settle")
	if !q.open[item] && q.read.err == nil {
		return false, nil
	}
	if err := q.appendLocked(inboxQueueLine{Op: inboxLineSettle, ItemID: item, Cause: cause}); err != nil {
		return false, err
	}
	delete(q.open, item)
	// A file that could not be read is never emptied: it may hold items.
	if len(q.open) == 0 && q.read.err == nil {
		q.emptyLocked("last_item_settled")
	}
	return true, nil
}

// emptyLocked truncates the file once no item in it is open. A failure is
// logged and leaves the settled lines in place: they are read as settled.
func (q *inboxQueueLog) emptyLocked(when string) {
	if err := os.Truncate(q.path, 0); err != nil {
		slog.Default().Warn("conversation.inbox.queue_empty_failed", "module", "conversation", "path", q.path, "when", when,
			"cause", err.Error(), "effect", "the settled lines stay in the file and are read as settled; it is emptied when no item is open again")
		return
	}
	q.torn = false
}

// holds reports whether the log holds item open.
func (q *inboxQueueLog) holds(item seam.OpaqueID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked("lookup")
	return q.open[item]
}

// takeReplay hands the items the file held open at its first read, and still
// holds open, to boot, once, with what that read found.
func (q *inboxQueueLog) takeReplay() ([]inboxQueueLine, inboxQueueRead) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked("restore")
	var out []inboxQueueLine
	for _, line := range q.replay {
		if q.open[line.ItemID] {
			out = append(out, line)
		}
	}
	q.replay = nil
	return out, q.read
}

func (q *inboxQueueLog) appendLocked(lines ...inboxQueueLine) error {
	var data []byte
	if q.torn {
		data = append(data, '\n')
	}
	for _, line := range lines {
		encoded, err := json.Marshal(line)
		if err != nil {
			return fmt.Errorf("encode inbox queue line: %w", err)
		}
		data = append(append(data, encoded...), '\n')
	}
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return fmt.Errorf("create folder for inbox queue log %s: %w", q.path, err)
	}
	file, err := os.OpenFile(q.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open inbox queue log %s: %w", q.path, err)
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		q.torn = true // part of the line may be in the file
		return fmt.Errorf("append inbox queue log %s: %w", q.path, err)
	}
	q.torn = false
	return nil
}

// loadLocked reads the file once: the latest queued line of every item with
// no settle line after it, in the order its first line was appended. during names
// the call that read it. A read that fails is logged here, with the path and
// cause, as a retried failure, and tried again by the next call; until one
// succeeds the open set is unknown, so requeue and settle lines are written
// anyway and the file is never emptied.
func (q *inboxQueueLog) loadLocked(during string) {
	if q.loaded {
		return
	}
	q.open, q.replay, q.ends, q.read = make(map[seam.OpaqueID]bool), nil, make(map[seam.OpaqueID]string), inboxQueueRead{}
	started := time.Now()
	defer func() { q.read.elapsed = time.Since(started) }()
	data, err := os.ReadFile(q.path)
	q.read.bytes = int64(len(data))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		q.read.err, q.torn = err, true // not loaded: the next call reads it again
		q.readFailedLocked(during, err)
		return
	}
	q.loaded = true
	q.readWorkedLocked(during)
	q.torn = len(data) > 0 && data[len(data)-1] != '\n'
	latest := make(map[seam.OpaqueID]inboxQueueLine)
	var order []seam.OpaqueID
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		if raw = bytes.TrimSpace(raw); len(raw) == 0 {
			continue
		}
		q.read.lines++
		var line inboxQueueLine
		if json.Unmarshal(raw, &line) != nil || line.ItemID == "" || (line.Op == inboxLineQueue && line.Item == nil) {
			q.read.skipped++ // a torn line from a crash mid-write
			continue
		}
		switch line.Op {
		case inboxLineQueue:
			if _, seen := latest[line.ItemID]; !seen {
				order = append(order, line.ItemID)
			}
			latest[line.ItemID], q.open[line.ItemID] = line, true
		case inboxLineSettle:
			if q.open[line.ItemID] {
				q.read.settled++
			}
			delete(q.open, line.ItemID)
			q.ends[line.ItemID] = line.Cause
		default:
			q.read.skipped++
		}
	}
	for _, id := range order {
		if q.open[id] {
			q.replay = append(q.replay, latest[id])
		}
	}
	if len(q.replay) == 0 && len(data) > 0 {
		q.emptyLocked("read_found_all_settled")
	}
}
