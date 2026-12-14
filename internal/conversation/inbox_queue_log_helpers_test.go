package conversation

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// queueLogLines reads the store's inbox queue log file as it is on disk.
func queueLogLines(t *testing.T, s *Store) []inboxQueueLine {
	t.Helper()
	q, err := s.inboxQueue()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(q.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []inboxQueueLine
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var line inboxQueueLine
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatalf("inbox queue log line %q: %v", raw, err)
		}
		out = append(out, line)
	}
	return out
}

// queuedLinesFor are the queued lines of one conversation, in file order.
func queuedLinesFor(t *testing.T, s *Store, conversation seam.OpaqueID) []inboxQueueLine {
	t.Helper()
	var out []inboxQueueLine
	for _, line := range queueLogLines(t, s) {
		if line.Op == inboxLineQueue && line.Item != nil && line.Item.ConversationID == conversation {
			out = append(out, line)
		}
	}
	return out
}

// queueLogOpen reports whether the queue log of this process holds the item
// open (queued with no settle line).
func queueLogOpen(t *testing.T, s *Store, item seam.OpaqueID) bool {
	t.Helper()
	q, err := s.inboxQueue()
	if err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loadLocked("test")
	return q.open[item]
}
