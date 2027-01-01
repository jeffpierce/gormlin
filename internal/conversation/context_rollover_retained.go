package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedRollover is one committed rollover fact read at boot; archived says
// the transcript that holds it lives in the archive home.
type retainedRollover struct {
	fact     rolloverFact
	archived bool
}

// retainedRolloverIndex is every rollover link the transcripts record. A
// record that cannot be read as a link is counted in unread and left out;
// nothing else depends on it.
type retainedRolloverIndex struct {
	facts  []retainedRollover
	unread int
	// summaries are both homes' transcript summaries (true: archive).
	summaries map[bool]map[string]*transcriptSummary
}

// rolloverNotices holds the rollover notices already logged in this process,
// so a record read at every start is reported once, not once per lookup.
var rolloverNotices sync.Map

func noteRolloverOnce(level slog.Level, key, msg string, args ...any) {
	if _, seen := rolloverNotices.LoadOrStore(key, true); seen {
		return
	}
	slog.Default().Log(context.Background(), level, msg, append([]any{"module", string(seam.ModuleConversation)}, args...)...)
}

// rolloverLinkReadable says whether a saved rollover names a link at all: a
// committed command from a different conversation into holder, the successor
// whose transcript holds the fact.
func rolloverLinkReadable(holder seam.OpaqueID, v seam.ContextRollover) error {
	switch {
	case v.CommandID == "":
		return fmt.Errorf("rollover fact names no command")
	case v.Phase != "committed":
		return fmt.Errorf("rollover fact %s is in phase %q, not committed", v.CommandID, v.Phase)
	case v.Successor == nil || v.Successor.ConversationID == "":
		return fmt.Errorf("rollover fact %s names no successor", v.CommandID)
	case v.Successor.ConversationID != holder:
		return fmt.Errorf("rollover fact %s names successor %s, not the transcript that holds it", v.CommandID, v.Successor.ConversationID)
	case v.Predecessor.ConversationID == "":
		return fmt.Errorf("rollover fact %s names no predecessor", v.CommandID)
	case v.Predecessor.ConversationID == v.Successor.ConversationID:
		return fmt.Errorf("rollover fact %s names %s as its own predecessor", v.CommandID, v.Predecessor.ConversationID)
	}
	return nil
}

// keepNewest keeps, for each command, predecessor and successor, the newest
// record that names it; an older record naming the same one is superseded.
// facts is ordered oldest first.
func (r *retainedRolloverIndex) keepNewest() {
	commands, predecessors, successors := map[seam.OpaqueID]seam.OpaqueID{}, map[seam.OpaqueID]seam.OpaqueID{}, map[seam.OpaqueID]seam.OpaqueID{}
	kept := make([]retainedRollover, 0, len(r.facts))
	for i := len(r.facts) - 1; i >= 0; i-- {
		v := r.facts[i].fact.View
		newer, shared := commands[v.CommandID], "command"
		if newer == "" {
			newer, shared = predecessors[v.Predecessor.ConversationID], "predecessor"
		}
		if newer == "" {
			newer, shared = successors[v.Successor.ConversationID], "successor"
		}
		if newer != "" {
			noteRolloverOnce(slog.LevelInfo, "superseded\x00"+string(v.CommandID)+"\x00"+string(newer), "conversation.context_rollover.record_superseded",
				"command_id", v.CommandID, "newer_command_id", newer, "shared", shared,
				"predecessor_conversation_id", v.Predecessor.ConversationID, "successor_conversation_id", v.Successor.ConversationID,
				"decision", "the newer rollover record is used")
			continue
		}
		commands[v.CommandID], predecessors[v.Predecessor.ConversationID], successors[v.Successor.ConversationID] = v.CommandID, v.CommandID, v.CommandID
		kept = append(kept, r.facts[i])
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	r.facts = kept
}

// publish adds every retained link to the hub. A record this process already
// holds for the same command, predecessor or successor is the current one and
// is kept.
func (r *retainedRolloverIndex) publish() int {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	rebuilt := 0
	legacy := make(map[seam.OpaqueID]seam.OpaqueID)
	for _, entry := range r.facts {
		v := entry.fact.View
		if held := heldRolloverLocked(v); held != "" {
			noteRolloverOnce(slog.LevelInfo, "held\x00"+string(v.CommandID)+"\x00"+string(held), "conversation.context_rollover.record_held",
				"command_id", v.CommandID, "held_command_id", held, "predecessor_conversation_id", v.Predecessor.ConversationID,
				"successor_conversation_id", v.Successor.ConversationID, "decision", "this process's record is kept")
			continue
		}
		start := entry.fact.Start
		start.Writer = v.Writer
		hub.rolloverOrder = append(hub.rolloverOrder, v.CommandID)
		hub.rollovers[v.CommandID] = &rolloverRecord{view: v, start: start}
		child := false
		if entry.fact.Authority != nil {
			child = entry.fact.Authority.Child != nil
		} else {
			legacy[v.Predecessor.ConversationID] = v.Successor.ConversationID
		}
		hub.bootstraps[v.Successor.ConversationID] = rolloverBootstrap{command: v.CommandID, content: v.Bootstrap, spawnedChild: child}
		rebuilt++
	}
	// Old links lack authority. Follow them forward from known children, not
	// in timestamp order. Each link is marked at most once, even in a cycle.
	for pred := range legacy {
		if !hub.bootstraps[pred].spawnedChild && !r.childSummary(pred) {
			continue
		}
		for id := legacy[pred]; id != "" && !hub.bootstraps[id].spawnedChild; id = legacy[id] {
			b := hub.bootstraps[id]
			b.spawnedChild = true
			hub.bootstraps[id] = b
		}
	}
	return rebuilt
}

func (r *retainedRolloverIndex) childSummary(pred seam.OpaqueID) bool {
	sum := r.summaries[false][string(pred)]
	if sum == nil {
		sum = r.summaries[true][string(pred)]
	}
	return sum != nil && sum.Facts != nil && sum.Facts.SpawnedChild
}

// heldRolloverLocked names the record the hub already holds for this
// command, predecessor or successor. The caller holds hub.mu.
func heldRolloverLocked(v seam.ContextRollover) seam.OpaqueID {
	for id, current := range hub.rollovers {
		if current == nil {
			continue
		}
		if id == v.CommandID || current.view.Predecessor.ConversationID == v.Predecessor.ConversationID ||
			(current.view.Successor != nil && current.view.Successor.ConversationID == v.Successor.ConversationID) {
			return id
		}
	}
	return ""
}
