package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// childResultDeclaration is the one stored fact on a published result's parent
// inbox item. Everything the operator's card shows is derived on demand.
func childResultDeclaration(resultID seam.OpaqueID) *seam.InboxChildResult {
	return &seam.InboxChildResult{Kind: seam.InboxChildResultV1, ResultID: resultID}
}

// ReadChildResultLabel names the child a published result came from, derived
// from the child's origin record on each read. It authorizes like the
// observation read: the result must be captured by a child this host admitted.
func (s *Store) ReadChildResultLabel(ctx context.Context, request seam.ChildResultObservationRequest) (seam.ChildResultLabel, error) {
	var out seam.ChildResultLabel
	if s == nil || s.homes == nil || !boundedIdentity(string(request.ResultID), 512) {
		return out, admissionProtocol("child_label_identity", "The child result label identity is invalid.")
	}
	producer, err := s.navigationProducer(request.ResultID)
	if err != nil {
		return out, err
	}
	obs, err := readChildResult(ctx, producer, request.ResultID)
	if err != nil {
		return out, err
	}
	st, err := s.children()
	if err != nil {
		return out, err
	}
	st.mu.Lock()
	title := st.origins[obs.ChildWorkOriginID].Command.Title
	st.mu.Unlock()
	agent, source := string(obs.Child.StandingAgentID), "agent_id"
	if name, nameErr := s.agentDisplayName(ctx, obs.Child.StandingAgentID); nameErr != nil {
		childLog(s).Debug("conversation.child.result_label_agent_unnamed", "module", "conversation", "result_id", obs.ResultID,
			"standing_agent_id", obs.Child.StandingAgentID, "cause", nameErr.Error(), "effect", "the label names the agent by its id")
	} else if name != "" {
		agent, source = name, "display_name"
	}
	childLog(s).Debug("conversation.child.result_label_read", "module", "conversation", "result_id", obs.ResultID,
		"child_conversation_id", obs.Child.ConversationID, "title_present", title != "", "agent_source", source)
	return seam.ChildResultLabel{SchemaVersion: seam.ChildResultLabelSchema, ResultID: obs.ResultID, Title: title, Agent: agent}, nil
}

// declareLegacyChildResults is part of the operator's hydration projection,
// never the model's transcript load. It declares the child results this host
// published before inbox items carried the declaration. The authority is the
// publication record (its wake origin is the inbox item id), never the item's
// text. Edited items stay undeclared. Slices are copied, so no shared
// transcript state is changed; nothing is cached.
func (s *Store) declareLegacyChildResults(t *seam.Transcript) {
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
	st, err := s.children()
	if err != nil {
		childLog(s).Warn("conversation.child.result_declaration_backfill_unavailable", "module", "conversation", "conversation_id", t.Conversation.ConversationID,
			"candidates", candidates, "cause", err.Error(), "effect", "older child results show as plain worker text")
		return
	}
	// One entry per publication this host holds; built per hydration, then dropped.
	byItem := map[seam.OpaqueID]seam.OpaqueID{}
	st.mu.Lock()
	for resultID, pub := range st.published {
		byItem[pub.Wake.WorkOriginID] = resultID
	}
	st.mu.Unlock()
	declare := func(itemID seam.OpaqueID) *seam.InboxChildResult {
		if resultID, ok := byItem[itemID]; ok {
			return childResultDeclaration(resultID)
		}
		return nil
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
	childLog(s).Debug("conversation.child.result_declaration_backfilled", "module", "conversation", "conversation_id", t.Conversation.ConversationID,
		"candidates", candidates, "declared", declared, "undeclared", candidates-declared)
}
