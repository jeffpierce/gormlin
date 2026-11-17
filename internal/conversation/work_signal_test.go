package conversation

import (
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type changeLog struct {
	mu   sync.Mutex
	seen []WorkChange
}

func (l *changeLog) add(c WorkChange) { l.mu.Lock(); l.seen = append(l.seen, c); l.mu.Unlock() }

func (l *changeLog) count(c WorkChange) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, got := range l.seen {
		if got == c {
			n++
		}
	}
	return n
}

// The work loops wake on these reports, so each producer must report its change: a lifecycle frame (never a
// stream delta, which would wake them per token) and an inbox list change. A stopped observer hears nothing.
func TestWorkChangesAreReportedByTheirProducers(t *testing.T) {
	log := &changeLog{}
	stop := (&Store{}).ObserveWorkChanges(log.add)
	conv := seam.OpaqueID("signal-" + string(seam.NewOpaqueID()))
	op := seam.NewOpaqueID()
	if _, err := storeJournalFrame(seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conv}, OperationID: op, EventKey: "delta-1", SchemaVersion: seam.SchemaStreamEvent}); err != nil {
		t.Fatal(err)
	}
	if got := log.count(WorkChangeTurn); got != 0 {
		t.Fatalf("a stream delta reported %d turn changes; it must report none", got)
	}
	if _, err := storeJournalFrame(seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conv}, OperationID: op, EventKey: "result", SchemaVersion: seam.SchemaResult, Payload: []byte(`{"outcome":"completed"}`)}); err != nil {
		t.Fatal(err)
	}
	if got := log.count(WorkChangeTurn); got != 1 {
		t.Fatalf("a result frame reported %d turn changes, want 1", got)
	}
	notifyInbox(conv)
	if got := log.count(WorkChangeInbox); got != 1 {
		t.Fatalf("an inbox change reported %d inbox changes, want 1", got)
	}
	stop()
	notifyInbox(conv)
	if got := log.count(WorkChangeInbox); got != 1 {
		t.Fatalf("a stopped observer was told %d inbox changes, want 1", got)
	}
}
