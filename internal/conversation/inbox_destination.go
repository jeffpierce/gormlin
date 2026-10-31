package conversation

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveInboxDestinationTx is a host read.
// It grants no producer permission and never resolves a standing Main route.
func (s *Store) ResolveInboxDestinationTx(ctx context.Context, parent seam.ConversationCoordinate) (seam.ConversationCoordinate, error) {
	if s == nil {
		return seam.ConversationCoordinate{}, admissionProtocol("store_unavailable", "The inbox writer does not belong to this store.")
	}
	destination, _, err := inboxDestination(ctx, parent)
	return destination, err
}

// ResolveInboxDestinationRead applies the same exact lineage read in an
// owner-validated read snapshot. It never admits work or creates a producer.
func (s *Store) ResolveInboxDestinationRead(ctx context.Context, parent seam.ConversationCoordinate) (seam.ConversationCoordinate, error) {
	if s == nil {
		return seam.ConversationCoordinate{}, admissionProtocol("store_unavailable", "The inbox read does not belong to this store.")
	}
	destination, _, err := inboxDestination(ctx, parent)
	return destination, err
}

// ReadInboxLineageReadTx returns the complete qualified conversation identity
// set for retained exports. Stable identity order is not message-history order.
func (s *Store) ReadInboxLineageReadTx(ctx context.Context, parent seam.ConversationCoordinate) ([]seam.ConversationCoordinate, error) {
	if s == nil {
		return nil, admissionProtocol("store_unavailable", "The inbox lineage read does not belong to this store.")
	}
	return inboxLineage(ctx, parent)
}

// ReadInboxLineageWriteTx requalifies the same retained identity set and performs no effect.
func (s *Store) ReadInboxLineageWriteTx(ctx context.Context, parent seam.ConversationCoordinate) ([]seam.ConversationCoordinate, error) {
	if s == nil {
		return nil, admissionProtocol("store_unavailable", "The inbox lineage writer does not belong to this store.")
	}
	return inboxLineage(ctx, parent)
}

func inboxLineage(ctx context.Context, parent seam.ConversationCoordinate) ([]seam.ConversationCoordinate, error) {
	_, chain, err := inboxDestination(ctx, parent)
	if err != nil {
		return nil, err
	}
	chain[parent.ConversationID] = struct{}{}
	ids := make([]seam.OpaqueID, 0, len(chain))
	for id := range chain {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	coordinates := make([]seam.ConversationCoordinate, 0, len(ids))
	for _, id := range ids {
		coordinate, readErr := readCoordinate(ctx, id)
		if readErr != nil {
			return nil, readErr
		}
		if coordinate.StandingAgentID != parent.StandingAgentID {
			return nil, admissionProtocol("inbox_lineage_standing", "A retained inbox conversation changed standing identity.")
		}
		coordinates = append(coordinates, coordinate)
	}
	return coordinates, nil
}

func inboxDestination(ctx context.Context, parent seam.ConversationCoordinate) (seam.ConversationCoordinate, map[seam.OpaqueID]struct{}, error) {
	if parent.ConversationID == "" || parent.StandingAgentID == "" || parent.HeadID == "" || parent.Generation < 0 {
		return seam.ConversationCoordinate{}, nil, admissionProtocol("inbox_parent_coordinate", "The retained inbox parent coordinate is incomplete.")
	}
	// The operator/resource already names this exact conversation.
	// Its head may have advanced before feedback or an inbox item is read.
	// Resolve that conversation's actual head, then reuse the committed-chain
	// authority. The immutable source and C6 publication rules stay unchanged.
	current, err := readCoordinate(ctx, parent.ConversationID)
	if err != nil {
		return seam.ConversationCoordinate{}, nil, err
	}
	if current.StandingAgentID != parent.StandingAgentID {
		return seam.ConversationCoordinate{}, nil, admissionProtocol("inbox_destination_standing", "The exact inbox destination changed standing identity.")
	}
	destination, _, chain, err := childResultDestination(ctx, current)
	return destination, chain, err
}
