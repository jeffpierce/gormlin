package conversation

import (
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The dispatch journal is in process only: an accepted operation lives exactly
// as long as the process (its frames are in frame_store.go). What outlives it
// is the committed pair and result line in the transcript file.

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
}

var journal = &journalBook{intents: map[string]*dispatchIntent{}}

// admitDispatchIntent records an accepted operation. At most one intent per
// conversation is active and a command id belongs to one operation.
func admitDispatchIntent(in dispatchIntent) error {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if in.OperationID == "" {
		return journalError(seam.CodeProtocolUnqualified, "dispatch_operation_missing", "The dispatch operation identity is unavailable.")
	}
	if journal.intents[in.OperationID] != nil {
		return journalError(seam.CodeConversationActionConflict, "dispatch_operation_reused", "This operation ID already belongs to an accepted command.")
	}
	for _, other := range journal.intents {
		if in.CommandID != "" && other.CommandID == in.CommandID {
			return journalError(seam.CodeConversationActionConflict, "command_already_admitted", "This command was already accepted. It was not sent again.")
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
// A dispatch that stops being active wakes archive and delete waiters.
func updateDispatchIntent(operationID string, fn func(*dispatchIntent)) bool {
	journal.mu.Lock()
	in := journal.intents[operationID]
	if in == nil {
		journal.mu.Unlock()
		return false
	}
	wasActive := in.Active
	fn(in)
	ended := wasActive && !in.Active
	journal.mu.Unlock()
	if ended {
		announceQuietChange()
	}
	return true
}
