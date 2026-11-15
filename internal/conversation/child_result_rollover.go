package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// childResultRolloverDepthBound is the most committed rollover links one
// destination walk follows.
const childResultRolloverDepthBound = 64

// childResultDestination follows committed context-rollover links from the
// parent's conversation to its newest successor by conversation identity. It
// stops at the first conversation with no committed successor, on a cycle, or
// at the depth bound; the last two are logged. No route/Main lookup.
func childResultDestination(ctx context.Context, parent seam.ConversationCoordinate) (seam.ConversationCoordinate, bool, map[seam.OpaqueID]struct{}, error) {
	return childResultDestinationWith(ctx, parent, readCoordinate)
}

func childResultDestinationWith(ctx context.Context, parent seam.ConversationCoordinate, read func(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)) (seam.ConversationCoordinate, bool, map[seam.OpaqueID]struct{}, error) {
	current, moved := parent, false
	chain := make(map[seam.OpaqueID]struct{})
	seen := map[seam.OpaqueID]bool{parent.ConversationID: true}
	for depth := 0; ; depth++ {
		command, found, err := joinRolloverCommandFor(ctx, current.ConversationID)
		if err != nil {
			return seam.ConversationCoordinate{}, false, nil, err
		}
		if !found {
			break
		}
		record, err := readContextRollover(ctx, command)
		if err != nil {
			return seam.ConversationCoordinate{}, false, nil, err
		}
		if record.Phase != "committed" || record.Successor == nil || record.Successor.ConversationID == "" {
			break
		}
		successorID := record.Successor.ConversationID
		if seen[successorID] {
			slog.Default().Warn("child result rollover chain cycles; stopping at the last distinct conversation", "effect", "the child result is delivered to the last distinct conversation",
				"module", "conversation", "conversation_id", string(current.ConversationID), "successor_conversation_id", string(successorID), "depth", depth)
			break
		}
		if depth >= childResultRolloverDepthBound {
			slog.Default().Warn("child result rollover chain reached its depth bound; stopping", "effect", "the child result is delivered at the depth bound",
				"module", "conversation", "conversation_id", string(current.ConversationID), "depth", depth)
			break
		}
		chain[successorID] = struct{}{}
		if current, err = read(ctx, successorID); err != nil {
			return seam.ConversationCoordinate{}, false, nil, err
		}
		seen[successorID] = true
		moved = true
	}
	return current, moved, chain, nil
}

func (s *Store) admitChildResultWake(ctx context.Context, producer *WorkProducer, cmd seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	destination, moved, _, err := childResultDestination(ctx, cmd.Source)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	cmd.Destination = destination
	canonical, err := canonicalizeWakeCommand(cmd)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	return s.admitWakeWithSource(ctx, producer, canonical, moved)
}
