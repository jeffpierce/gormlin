package conversation

import (
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The dispatch journal is in process only: an accepted operation, its stream
// frames and its delivery watermarks live exactly as long as the process. What
// outlives it is the committed pair and result line in the transcript file.

// dispatchIntent is one accepted operation's reservation of its conversation.
type dispatchIntent struct {
	OperationID, CommandID, ConversationID string
	ExpectedHeadID                         string
	ExpectedGeneration                     int64
	CommandJSON, AcceptedJSON, OriginJSON  string
	State                                  string
	Active                                 bool
	AcceptedAt                             time.Time
	EffectStartedAt, TerminalAt            *time.Time
	TerminalReason                         string
	PairCommitted                          bool // a (possibly partial) assistant message was committed for it
	// Accepted and Origin are the typed acceptance (Origin.Endpoint set) the
	// JSON fields encode; live controls and readers qualify against them.
	Accepted seam.Accepted
	Origin   seam.AcceptedOrigin
}

type journalBook struct {
	mu      sync.Mutex
	intents map[string]*dispatchIntent
	frames  map[string][]seam.ConversationFrame // by conversation, in sequence order
}

var journal = &journalBook{intents: map[string]*dispatchIntent{}, frames: map[string][]seam.ConversationFrame{}}

// admitDispatchIntent records an accepted operation. At most one intent per
// conversation is active and a command id belongs to one operation.
func admitDispatchIntent(in dispatchIntent) error {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if _, dup := journal.intents[in.OperationID]; dup {
		return journalError(seam.CodeConversationActionConflict, "operation_reused", "This operation identity was already accepted.")
	}
	for _, other := range journal.intents {
		if other.CommandID == in.CommandID {
			return journalError(seam.CodeConversationActionConflict, "command_reused", "This command identity belongs to another accepted operation.")
		}
		if in.Active && other.Active && other.ConversationID == in.ConversationID {
			return journalError(seam.CodeConversationBusy, "operation_still_active", "A reply is still running for this conversation.")
		}
	}
	copied := in
	journal.intents[in.OperationID] = &copied
	return nil
}

// dispatchIntentFor returns a copy of one operation's intent.
func dispatchIntentFor(operationID string) (dispatchIntent, bool) {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if in := journal.intents[operationID]; in != nil {
		return *in, true
	}
	return dispatchIntent{}, false
}

// activeIntentFor returns the conversation's active intents, oldest first.
func activeIntentsFor(conversationID string) []dispatchIntent {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	var out []dispatchIntent
	for _, in := range journal.intents {
		if in.Active && in.ConversationID == conversationID {
			out = append(out, *in)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AcceptedAt.Before(out[j].AcceptedAt) })
	return out
}

// updateDispatchIntent applies fn to the live intent; false if there is none.
func updateDispatchIntent(operationID string, fn func(*dispatchIntent)) bool {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	in := journal.intents[operationID]
	if in == nil {
		return false
	}
	fn(in)
	return true
}

// storeJournalFrame assigns the next conversation sequence to a frame and keeps
// it. One frame per (operation, event key).
func storeJournalFrame(frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	conv := string(frame.ConversationID)
	var next int64
	for _, f := range journal.frames[conv] {
		if f.OperationID == frame.OperationID && f.EventKey == frame.EventKey {
			return f, journalError(seam.CodeProtocolUnqualified, "frame_duplicate", "The operation already has a frame with this event key.")
		}
		if f.ConversationSequence > next {
			next = f.ConversationSequence
		}
	}
	frame.ConversationSequence = next + 1
	if frame.FrameID == "" {
		frame.FrameID = seam.NewOpaqueID()
	}
	if frame.CreatedAt.IsZero() {
		frame.CreatedAt = time.Now().UTC()
	}
	journal.frames[conv] = append(journal.frames[conv], frame)
	return frame, nil
}

// journalFramesAfter returns a conversation's frames past a sequence.
func journalFramesAfter(conversationID string, after int64) []seam.ConversationFrame {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	var out []seam.ConversationFrame
	for _, f := range journal.frames[conversationID] {
		if f.ConversationSequence > after {
			out = append(out, f)
		}
	}
	return out
}

func journalLatestSequence(conversationID string) int64 {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if fs := journal.frames[conversationID]; len(fs) > 0 {
		return fs[len(fs)-1].ConversationSequence
	}
	return 0
}
