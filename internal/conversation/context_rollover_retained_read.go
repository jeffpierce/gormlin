package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readRetainedRollovers reads the rollover links of every transcript in both
// homes from the transcripts' summaries; no transcript is parsed for them. A
// rollover fact is the link from a predecessor to the successor it names.
// Only a record that cannot be read as a link is left out, reported once with
// its conversation and the exact cause. The error is the caller's
// cancellation and nothing else.
func readRetainedRollovers(ctx context.Context, active *TranscriptFiles) (retainedRolloverIndex, int, error) {
	out := retainedRolloverIndex{summaries: map[bool]map[string]*transcriptSummary{}}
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
		entries, err := home.files.summaries(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return out, scanned, ctx.Err()
			}
			noteRolloverOnce(slog.LevelWarn, "home\x00"+home.files.root+"\x00"+err.Error(), "conversation.context_rollover.home_unread",
				"archived", home.archived, "cause", err.Error(), "effect", "rollover links held in this home are not followed this start")
			continue
		}
		scanned += len(entries)
		held := make(map[string]*transcriptSummary, len(entries))
		out.summaries[home.archived] = held
		for _, entry := range entries {
			name := entry.id
			held[name] = entry.sum
			if seen[name] {
				noteRolloverOnce(slog.LevelInfo, "both_homes\x00"+name, "conversation.context_rollover.copy_in_both_homes",
					"conversation_id", name, "decision", "the active copy's rollover link is used")
				continue
			}
			seen[name] = true
			if err = ctx.Err(); err != nil {
				return out, scanned, err
			}
			fact, found, err := rolloverFromSummary(name, entry.sum)
			if err != nil {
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

// rolloverFromSummary returns the last rollover fact of one transcript that
// reads as a link, from the rollover fact values its summary holds. Earlier
// differing facts are superseded by it.
func rolloverFromSummary(name string, sum *transcriptSummary) (rolloverFact, bool, error) {
	if sum.Unreadable != "" {
		return rolloverFact{}, false, errors.New(sum.Unreadable)
	}
	var saved *rolloverFact
	var unread error
	for _, raw := range sum.Rollovers {
		var fact rolloverFact
		if err := json.Unmarshal(raw, &fact); err != nil {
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

// successorStated reports, from the summaries, that a committed rollover's
// successor already states every setup step completeRolloverSuccessor would
// write (root, head, meta, model choice, workspace), so settling it would
// write nothing and its transcript is not opened. It returns the successor's
// head. Anything it cannot tell from the summaries is left to the settlement.
func (r *retainedRolloverIndex) successorStated(ctx context.Context, fact rolloverFact) (*Head, bool) {
	v := fact.View
	if v.Successor == nil {
		return nil, false
	}
	succID, predID := v.Successor.ConversationID, v.Predecessor.ConversationID
	succ := r.summaries[false][string(succID)]
	if succ == nil || succ.Unreadable != "" || !succ.Root || succ.Head == nil || !succ.Meta {
		return nil, false
	}
	if !succ.Choice && !liveChoiceHeld(succID) {
		// copyRolloverModelChoice reads the active predecessor, else the archived one.
		pred := r.summaries[false][string(predID)]
		if pred == nil {
			pred = r.summaries[true][string(predID)]
		}
		if pred == nil || pred.Unreadable != "" || pred.Choice || liveChoiceHeld(predID) {
			return nil, false
		}
	}
	own, err := readWorkspace(ctx, succID)
	if err != nil {
		return nil, false
	}
	if own.Revision == 0 {
		before, err := readWorkspace(ctx, predID)
		if err != nil || before.Revision != 0 {
			return nil, false
		}
	}
	return succ.Head, true
}

// liveChoiceHeld reports a model choice this process already holds for the
// conversation, which loadConversationChoice answers before its transcript.
func liveChoiceHeld(id seam.OpaqueID) bool {
	live.mu.Lock()
	defer live.mu.Unlock()
	_, ok := live.choices[id]
	return ok
}
