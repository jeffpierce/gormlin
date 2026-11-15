package conversation

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcileRestoredInbox selects a duplicated item's furthest retained copy
// only when every copy is identical and a committed rollover chain proves the
// placement. A partial rehome can retain the same item in both transcripts.
func (s *Store) reconcileRestoredInbox(ctx context.Context, items []seam.InboxItem) ([]seam.InboxItem, error) {
	groups := make(map[seam.OpaqueID][]seam.InboxItem)
	order := make([]seam.OpaqueID, 0, len(items))
	for _, item := range items {
		if len(groups[item.ItemID]) == 0 {
			order = append(order, item.ItemID)
		}
		groups[item.ItemID] = append(groups[item.ItemID], item)
	}
	out := make([]seam.InboxItem, 0, len(order))
	var failures []error
	for _, id := range order {
		copies := groups[id]
		if len(copies) == 1 {
			out = append(out, copies[0])
			continue
		}
		chosen, err := s.resolveRestoredInboxCopies(ctx, id, copies)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		out = append(out, chosen)
	}
	return out, errors.Join(failures...)
}

func (s *Store) resolveRestoredInboxCopies(ctx context.Context, id seam.OpaqueID, copies []seam.InboxItem) (seam.InboxItem, error) {
	chosen := copies[0]
	for _, candidate := range copies[1:] {
		left, right := chosen, candidate
		left.ConversationID, right.ConversationID = "", ""
		if !reflect.DeepEqual(left, right) {
			return seam.InboxItem{}, fmt.Errorf("conversation: inbox item %s has conflicting retained copies; rehome placement is unavailable", id)
		}
		forward, err := s.committedInboxSuccessor(ctx, chosen.ConversationID, candidate.ConversationID)
		if err != nil {
			return seam.InboxItem{}, err
		}
		if forward {
			chosen = candidate
			continue
		}
		backward, err := s.committedInboxSuccessor(ctx, candidate.ConversationID, chosen.ConversationID)
		if err != nil {
			return seam.InboxItem{}, err
		}
		if !backward {
			return seam.InboxItem{}, fmt.Errorf("conversation: inbox item %s has copies without an exact committed successor chain", id)
		}
	}
	return chosen, nil
}

func (s *Store) committedInboxSuccessor(ctx context.Context, from, to seam.OpaqueID) (bool, error) {
	if from == "" || to == "" || from == to {
		return false, nil
	}
	seen := map[seam.OpaqueID]bool{from: true}
	for current := from; ; {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		rollover, err := s.ReadContextSuccessor(ctx, current)
		if err != nil {
			return false, err
		}
		if rollover.CommandID == "" || rollover.Phase != "committed" || rollover.Successor == nil {
			return false, nil
		}
		next := rollover.Successor.ConversationID
		if rollover.Predecessor.ConversationID != current || next == "" || seen[next] ||
			rollover.Predecessor.StandingAgentID == "" || rollover.Predecessor.StandingAgentID != rollover.Successor.StandingAgentID {
			return false, fmt.Errorf("conversation: invalid committed successor chain from %s", from)
		}
		if next == to {
			return true, nil
		}
		seen[next] = true
		current = next
	}
}
