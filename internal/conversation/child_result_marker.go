package conversation

import (
	"context"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// childResultMarker declares a published child result on its parent inbox
// item. It reads the same shaped delivery the parent model receives, so the
// operator's card shows exactly the final text that was delivered.
func (s *Store) childResultMarker(ctx context.Context, st *childState, obs seam.ChildResultObservation) *seam.InboxChildResult {
	delivered := shapeChildDelivery(obs)
	var texts []string
	if delivered.Response != nil {
		for _, b := range delivered.Response.Blocks {
			texts = append(texts, b.Text)
		}
	}
	st.mu.Lock()
	title := st.origins[obs.ChildWorkOriginID].Command.Title
	st.mu.Unlock()
	agent, err := s.agentDisplayName(ctx, obs.Child.StandingAgentID)
	if err != nil || agent == "" {
		cause := "no display name"
		if err != nil {
			cause = err.Error()
		}
		childLog(s).Debug("conversation.child.result_marker_agent_unnamed", "module", "conversation", "result_id", obs.ResultID, "standing_agent_id", obs.Child.StandingAgentID, "cause", cause, "effect", "the card names the agent by its id")
		agent = string(obs.Child.StandingAgentID)
	}
	marker := &seam.InboxChildResult{Kind: seam.InboxChildResultV1, ResultID: obs.ResultID, Title: title, Agent: agent, Outcome: obs.Outcome,
		FinalText: strings.Join(texts, "\n"), FinalTextNote: delivered.Transcript.FinalTextNote, ToolCalls: delivered.Transcript.ToolCalls}
	childLog(s).Debug("conversation.child.result_marker_declared", "module", "conversation", "result_id", obs.ResultID, "child_conversation_id", obs.Child.ConversationID,
		"outcome", obs.Outcome, "title_present", title != "", "final_text_bytes", len(marker.FinalText), "final_text_note_present", marker.FinalTextNote != "", "tool_calls", marker.ToolCalls)
	return marker
}

// legacyChildMarkers keeps, by inbox item id, what a backfill decided for the
// process: the declaration, or nil for an agent item no publication names (a
// teams message). A captured result does not change, and transcripts are loaded
// on every model turn and hydration, which must not reshape each child
// transcript again.
var legacyChildMarkers sync.Map

// declareLegacyChildResults declares, on a loaded transcript, the child results
// this host published before inbox items carried the declaration. The authority
// is the publication record (its wake origin is the inbox item id), never the
// item's text. Edited items stay undeclared: the operator's text replaced the
// result. Slices are copied, so no shared transcript state is changed.
func (s *Store) declareLegacyChildResults(ctx context.Context, t *seam.Transcript) {
	undeclared := func(origin seam.InboxOrigin, marker *seam.InboxChildResult, edited seam.OpaqueID) bool {
		return origin == seam.InboxOriginAgent && marker == nil && edited == ""
	}
	candidates := 0
	for _, e := range t.Entries {
		for _, item := range e.InboxItems {
			if undeclared(item.Origin, item.ChildResult, item.EditedBy) {
				candidates++
			}
		}
		if e.WorkingTurns != nil {
			for _, turn := range e.WorkingTurns.Turns {
				for _, link := range turn.ControlLinks {
					if link.InboxItemID != "" && undeclared(link.InboxOrigin, link.InboxChildResult, link.InboxEditedBy) {
						candidates++
					}
				}
			}
		}
	}
	if candidates == 0 {
		return
	}
	var st *childState
	var byItem map[seam.OpaqueID]seam.ChildResultObservation
	fresh, unavailable := 0, false
	declare := func(itemID seam.OpaqueID) *seam.InboxChildResult {
		if cached, hit := legacyChildMarkers.Load(itemID); hit {
			return cached.(*seam.InboxChildResult)
		}
		if unavailable {
			return nil
		}
		if byItem == nil {
			var err error
			if st, err = s.children(); err != nil {
				unavailable = true
				childLog(s).Warn("conversation.child.result_marker_backfill_unavailable", "module", "conversation", "conversation_id", t.Conversation.ConversationID, "candidates", candidates, "cause", err.Error(), "effect", "older child results show as plain worker text")
				return nil
			}
			byItem = map[seam.OpaqueID]seam.ChildResultObservation{}
			st.mu.Lock()
			for id, pub := range st.published {
				if obs, ok := st.results[id]; ok {
					byItem[pub.Wake.WorkOriginID] = obs
				}
			}
			st.mu.Unlock()
		}
		var m *seam.InboxChildResult
		if obs, ok := byItem[itemID]; ok {
			m = s.childResultMarker(ctx, st, obs)
		}
		legacyChildMarkers.Store(itemID, m)
		fresh++
		return m
	}
	declared := 0
	for i := range t.Entries {
		e := &t.Entries[i]
		e.InboxItems = append([]seam.InboxItem(nil), e.InboxItems...)
		for j := range e.InboxItems {
			if item := &e.InboxItems[j]; undeclared(item.Origin, item.ChildResult, item.EditedBy) {
				if item.ChildResult = declare(item.ItemID); item.ChildResult != nil {
					declared++
				}
			}
		}
		if e.WorkingTurns == nil {
			continue
		}
		working := *e.WorkingTurns
		working.Turns = append([]seam.WorkingTurn(nil), working.Turns...)
		for k := range working.Turns {
			links := append([]seam.WorkingTurnControlLink(nil), working.Turns[k].ControlLinks...)
			for l := range links {
				if link := &links[l]; link.InboxItemID != "" && undeclared(link.InboxOrigin, link.InboxChildResult, link.InboxEditedBy) {
					if link.InboxChildResult = declare(link.InboxItemID); link.InboxChildResult != nil {
						declared++
					}
				}
			}
			working.Turns[k].ControlLinks = links
		}
		e.WorkingTurns = &working
	}
	if fresh > 0 {
		childLog(s).Debug("conversation.child.result_marker_backfilled", "module", "conversation", "conversation_id", t.Conversation.ConversationID,
			"candidates", candidates, "declared", declared, "undeclared", candidates-declared, "newly_decided", fresh)
	}
}
