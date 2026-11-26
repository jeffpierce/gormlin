package conversation

import (
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type changeRecorder struct {
	mu   sync.Mutex
	seen []string
}

func (r *changeRecorder) Changed(topic seam.StateTopic, scope string, _ int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, string(topic)+"/"+scope)
}

// The inbox and frame owners report to the sink; a conversation re-homed by rollover reports both ends.
func TestOwnersReportTopicChanges(t *testing.T) {
	rec := &changeRecorder{}
	(&Store{}).SetStateChangeSink(rec)
	defer (&Store{}).SetStateChangeSink(nil)
	notifyInbox("from")
	notifyState(seam.StateTopicConversationFrames, "c1", 7)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.seen) != 2 || rec.seen[0] != "conversation.inbox/from" || rec.seen[1] != "conversation.frames/c1" {
		t.Fatalf("seen = %v", rec.seen)
	}
}

func TestFrameStoreReportsAppendedFrame(t *testing.T) {
	rec := &changeRecorder{}
	(&Store{}).SetStateChangeSink(rec)
	defer (&Store{}).SetStateChangeSink(nil)
	// Fresh IDs each run: the frame book is process-wide, so the same operation and event key appended by an earlier
	// run (go test -count=2) would be refused as a duplicate.
	conv := seam.NewOpaqueID()
	frame := seam.ConversationFrame{OperationID: seam.NewOpaqueID(), EventKey: "push-key"}
	frame.ConversationID = conv
	if _, err := storeJournalFrame(frame); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	found := false
	for _, item := range rec.seen {
		found = found || item == "conversation.frames/"+string(conv)
	}
	if !found {
		t.Fatalf("seen = %v, want a frames push for the conversation", rec.seen)
	}
}
