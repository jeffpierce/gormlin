package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveInboxDestination is a host read.
// It grants no producer permission and never resolves a standing Main route.
func (s *Store) ResolveInboxDestination(ctx context.Context, parent seam.ConversationCoordinate) (seam.ConversationCoordinate, error) {
	if s == nil {
		return seam.ConversationCoordinate{}, admissionProtocol("store_unavailable", "The inbox writer does not belong to this store.")
	}
	destination, _, err := inboxDestination(ctx, parent)
	return destination, err
}

// InboxConversations lists the recorded parent and the conversations its
// committed rollovers continued into, in order. Run exports and the submitter
// check need only those records, even when a transcript has since moved.
func (s *Store) InboxConversations(ctx context.Context, parent seam.ConversationCoordinate) ([]seam.ConversationCoordinate, error) {
	_, chain, err := s.retainedDecisionScope(ctx, parent)
	if err != nil {
		return nil, err
	}
	out := make([]seam.ConversationCoordinate, 1, 1+len(chain))
	out[0] = parent
	for _, link := range chain {
		out = append(out, *link.Successor)
	}
	return out, nil
}

func inboxDestination(ctx context.Context, parent seam.ConversationCoordinate) (seam.ConversationCoordinate, map[seam.OpaqueID]struct{}, error) {
	if parent.ConversationID == "" || parent.StandingAgentID == "" {
		return seam.ConversationCoordinate{}, nil, admissionProtocol("inbox_parent_coordinate", "The retained inbox parent coordinate is incomplete.")
	}
	// Address feedback to the parent's live inbox, including a later head.
	current, err := readCoordinate(ctx, parent.ConversationID)
	if err != nil {
		return seam.ConversationCoordinate{}, nil, err
	}
	destination, _, chain, err := childResultDestination(ctx, current)
	if err == nil && destination.StandingAgentID != parent.StandingAgentID {
		return seam.ConversationCoordinate{}, nil, admissionConflict("inbox_destination_changed", "The inbox destination belongs to a different agent.")
	}
	return destination, chain, err
}
