package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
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

// readRetainedRollovers reads the rollover facts of every transcript in both
// homes. A rollover fact is the link from a predecessor to the successor it
// names. The links are read the way every other reader reads a transcript (a
// torn final line is ignored); only a record that cannot be read as a link is
// left out, reported once with its conversation and the exact cause. The
// error is the caller's cancellation and nothing else.
func readRetainedRollovers(ctx context.Context, active *TranscriptFiles) (retainedRolloverIndex, int, error) {
	var out retainedRolloverIndex
	homes := []struct {
		files    *TranscriptFiles
		archived bool
	}{{active, false}}
	if archive, err := active.archiveView(); err != nil {
		noteRolloverOnce(slog.LevelWarn, "home\x00archive\x00"+err.Error(), "conversation.context_rollover.home_unread",
			"home", "archive", "cause", err.Error(), "effect", "rollover links held in the archive home are not followed this start")
	} else {
		homes = append(homes, struct {
			files    *TranscriptFiles
			archived bool
		}{archive, true})
	}
	seen := map[string]bool{}
	scanned := 0
	for _, home := range homes {
		ids, err := home.files.ConversationIDs(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return out, scanned, ctx.Err()
			}
			noteRolloverOnce(slog.LevelWarn, "home\x00"+home.files.root+"\x00"+err.Error(), "conversation.context_rollover.home_unread",
				"archived", home.archived, "cause", err.Error(), "effect", "rollover links held in this home are not followed this start")
			continue
		}
		scanned += len(ids)
		for _, name := range ids {
			if seen[name] {
				noteRolloverOnce(slog.LevelInfo, "both_homes\x00"+name, "conversation.context_rollover.copy_in_both_homes",
					"conversation_id", name, "decision", "the active copy's rollover link is used")
				continue
			}
			seen[name] = true
			fact, found, err := readRetainedRolloverFact(ctx, home.files, name)
			if err != nil {
				if ctx.Err() != nil {
					return out, scanned, ctx.Err()
				}
				out.unread++
				noteRolloverOnce(slog.LevelWarn, "unread\x00"+name+"\x00"+err.Error(), "conversation.context_rollover.record_unread",
					"conversation_id", name, "archived", home.archived, "cause", err.Error(),
					"effect", "this conversation's rollover link is not followed; every other link is")
				continue
			}
			if found {
				out.facts = append(out.facts, retainedRollover{fact, home.archived})
			}
		}
	}
	sort.SliceStable(out.facts, func(i, j int) bool {
		a, b := out.facts[i].fact.View, out.facts[j].fact.View
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.CommandID < b.CommandID
	})
	out.keepNewest()
	return out, scanned, nil
}

// readRetainedRolloverFact returns the last rollover fact of one transcript
// that reads as a link. Earlier differing facts are superseded by it.
func readRetainedRolloverFact(ctx context.Context, files *TranscriptFiles, name string) (rolloverFact, bool, error) {
	if err := ctx.Err(); err != nil {
		return rolloverFact{}, false, err
	}
	files.mu.Lock()
	path, transcriptID, err := files.path(name)
	var state *transcriptFileState
	if err == nil {
		state, err = readTranscriptFile(path, name, transcriptID, false)
	}
	files.mu.Unlock()
	if err != nil {
		return rolloverFact{}, false, err
	}
	var saved *rolloverFact
	var unread error
	for _, line := range state.ordered {
		if line.Kind != factKinds || line.Fact != factRollover {
			continue
		}
		var fact rolloverFact
		if err := json.Unmarshal(line.Value, &fact); err != nil {
			unread = fmt.Errorf("decode rollover fact: %w", err)
			continue
		}
		if err := rolloverLinkReadable(seam.OpaqueID(name), fact.View); err != nil {
			unread = err
			continue
		}
		if saved != nil && !reflect.DeepEqual(*saved, fact) {
			noteRolloverOnce(slog.LevelInfo, "superseded_line\x00"+name+"\x00"+string(saved.View.CommandID), "conversation.context_rollover.record_superseded",
				"conversation_id", name, "command_id", saved.View.CommandID, "newer_command_id", fact.View.CommandID,
				"decision", "the later rollover fact in this transcript is used")
		}
		saved = &fact
	}
	if saved == nil && unread != nil {
		return rolloverFact{}, false, unread
	}
	if saved == nil {
		return rolloverFact{}, false, nil
	}
	if unread != nil {
		noteRolloverOnce(slog.LevelWarn, "unread_line\x00"+name+"\x00"+unread.Error(), "conversation.context_rollover.record_unread",
			"conversation_id", name, "cause", unread.Error(), "effect", "that line is not followed; the transcript's readable rollover fact is")
	}
	return *saved, true, nil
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
		hub.bootstraps[v.Successor.ConversationID] = rolloverBootstrap{command: v.CommandID, content: v.Bootstrap}
		rebuilt++
	}
	return rebuilt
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
