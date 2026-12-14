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
// "queued" line for the same item (an edit, a move to a rollover successor)
// replaces it and keeps its place. A "settled" line says it left the queue:
// delivered to the model, removed, cancelled, failed, or its conversation
// archived. Boot puts every item with no settle line back in the inbox as
// pending, in arrival order (RestoreDurableInbox).
//
// The settle line is written after the delivery, so a crash between the two
// replays the message and it can be delivered twice. That is deliberate: a
// single-user desktop app keeps the queue simple instead of building a
// mechanism to guard a harmless edge case (docs/manual/chat.md).
//
// An append opens the file for append and writes the line. A torn last line
// (a crash mid-write) is skipped when the file is read. The first read
// rewrites the file with only the open items, and the file is emptied when
// the last open item settles.
const inboxQueueFile = "context/inbox_queue.jsonl"

type inboxQueueLog struct {
	mu     sync.Mutex
	path   string
	loaded bool
	open   map[seam.OpaqueID]bool
	// replay is what the file held open when it was first read, in arrival
	// order; RestoreDurableInbox takes it once.
	replay []inboxQueueLine
	read   inboxQueueRead
}

// inboxQueueRead is what the first read of the file found.
type inboxQueueRead struct {
	bytes                   int64
	lines, skipped, settled int
	elapsed                 time.Duration
	err, compactErr         error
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

// queued appends the item's queued line.
func (q *inboxQueueLog) queued(line inboxQueueLine) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked()
	if err := q.appendLocked(line); err != nil {
		return err
	}
	q.open[line.ItemID] = true
	return nil
}

// settled appends the settle line of an item the log holds open and reports
// whether it wrote one. The last open item settling empties the file.
func (q *inboxQueueLog) settled(item seam.OpaqueID, cause string) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked()
	if !q.open[item] {
		return false, nil
	}
	if err := q.appendLocked(inboxQueueLine{Op: inboxLineSettle, ItemID: item, Cause: cause}); err != nil {
		return false, err
	}
	delete(q.open, item)
	// A file that could not be read is never emptied: it may hold items.
	if len(q.open) == 0 && q.read.err == nil {
		if err := os.Truncate(q.path, 0); err != nil {
			return true, fmt.Errorf("empty inbox queue log %s: %w", q.path, err)
		}
	}
	return true, nil
}

// takeReplay hands the items the file held open at its first read to boot,
// once, with what that read found.
func (q *inboxQueueLog) takeReplay() ([]inboxQueueLine, inboxQueueRead) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked()
	out := q.replay
	q.replay = nil
	return out, q.read
}

func (q *inboxQueueLog) appendLocked(line inboxQueueLine) error {
	data, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("encode inbox queue line: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return fmt.Errorf("create folder for inbox queue log %s: %w", q.path, err)
	}
	file, err := os.OpenFile(q.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open inbox queue log %s: %w", q.path, err)
	}
	_, err = file.Write(append(data, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("append inbox queue log %s: %w", q.path, err)
	}
	return nil
}

// loadLocked reads the file once: the latest queued line of every item with
// no settle line after it, in the order the items first arrived.
func (q *inboxQueueLog) loadLocked() {
	if q.loaded {
		return
	}
	q.loaded, q.open = true, make(map[seam.OpaqueID]bool)
	started := time.Now()
	defer func() { q.read.elapsed = time.Since(started) }()
	data, err := os.ReadFile(q.path)
	q.read.bytes = int64(len(data))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			q.read.err = err
		}
		return
	}
	latest := make(map[seam.OpaqueID]inboxQueueLine)
	var order []seam.OpaqueID
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		if raw = bytes.TrimSpace(raw); len(raw) == 0 {
			continue
		}
		q.read.lines++
		var line inboxQueueLine
		if json.Unmarshal(raw, &line) != nil || line.ItemID == "" || (line.Op == inboxLineQueue && line.Item == nil) {
			q.read.skipped++ // a torn last line from a crash mid-write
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
		default:
			q.read.skipped++
		}
	}
	for _, id := range order {
		if q.open[id] {
			q.replay = append(q.replay, latest[id])
		}
	}
	if q.read.lines > len(q.replay) {
		q.read.compactErr = q.rewriteLocked()
	}
}

// rewriteLocked replaces the file with the queued lines of the open items: a
// temporary file renamed over it, or an empty file when nothing is open.
func (q *inboxQueueLog) rewriteLocked() error {
	if len(q.replay) == 0 {
		return os.Truncate(q.path, 0)
	}
	var buf bytes.Buffer
	for _, line := range q.replay {
		data, err := json.Marshal(line)
		if err != nil {
			return err
		}
		buf.Write(append(data, '\n'))
	}
	tmp := q.path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, q.path)
}

// appendQueueLog writes the queued line of item; the caller logs a failure.
func (s *Store) appendQueueLog(item seam.InboxItem, replay *inboxReplay) error {
	q, err := s.inboxQueue()
	if err != nil {
		return err
	}
	return q.queued(replayQueueLine(item, replay))
}

// settleQueuedInbox writes that the items left the queue. A failed write is
// logged: the item can be offered again after a restart.
func settleQueuedInbox(log *slog.Logger, h *homes.Homes, items []seam.InboxItem, cause string) {
	if len(items) == 0 {
		return
	}
	q, err := processFlight.inboxQueueAt(h)
	for _, item := range items {
		wrote := false
		if q != nil {
			wrote, err = q.settled(item.ItemID, cause)
		}
		switch {
		case err != nil && wrote:
			log.Warn("conversation.inbox.queue_empty_failed", "module", "conversation", "conversation_id", item.ConversationID,
				"item_id", item.ItemID, "cause", err.Error(), "effect", "the settled lines stay in the file until the next start rewrites it")
		case err != nil:
			log.Warn("conversation.inbox.queue_settle_failed", "module", "conversation", "conversation_id", item.ConversationID,
				"item_id", item.ItemID, "settle_cause", cause, "cause", err.Error(), "effect", "the message can be offered again after a restart")
		case wrote:
			log.Debug("conversation.inbox.queue_settled", "module", "conversation", "conversation_id", item.ConversationID,
				"item_id", item.ItemID, "settle_cause", cause)
		}
	}
}

func (s *Store) settleInboxQueued(items []seam.InboxItem, cause string) {
	settleQueuedInbox(s.log, s.homes, items, cause)
}
