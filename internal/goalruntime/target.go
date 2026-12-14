package goalruntime

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type lineageReader interface {
	ReadContextSuccessor(context.Context, seam.OpaqueID) (seam.ContextRollover, error)
	ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
}

type targetResolver struct{ reader lineageReader }

func NewTargetResolver(reader interface {
	ReadContextSuccessor(context.Context, seam.OpaqueID) (seam.ContextRollover, error)
	ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
}) seam.GoalTargetResolver {
	return targetResolver{reader: reader}
}

func (r targetResolver) ResolveGoalTarget(ctx context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	if r.reader == nil {
		return seam.GoalTarget{}, fmt.Errorf("goal target resolver is unavailable")
	}
	var archived func(context.Context, seam.OpaqueID) bool
	if historical, ok := r.reader.(interface {
		ReadHistoricalConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
	}); ok {
		archived = func(ctx context.Context, id seam.OpaqueID) bool {
			_, err := historical.ReadHistoricalConversationCoordinate(ctx, id)
			return err == nil
		}
	}
	return resolveGoalTarget(ctx, principal, standing, original,
		r.reader.ReadContextSuccessor, r.reader.ReadConversationCoordinate, archived)
}

func resolveGoalTarget(ctx context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate,
	readSuccessor func(context.Context, seam.OpaqueID) (seam.ContextRollover, error), readCoordinate func(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error),
	archived func(context.Context, seam.OpaqueID) bool) (seam.GoalTarget, error) {
	if standing == "" || original.ConversationID == "" || original.StandingAgentID != standing {
		return seam.GoalTarget{}, fmt.Errorf("goal target identity is incomplete")
	}
	current := original
	links := make([]seam.GoalTargetSuccessor, 0, 2)
	seen := map[seam.OpaqueID]bool{current.ConversationID: true}
	for {
		rollover, err := readSuccessor(ctx, current.ConversationID)
		if err != nil {
			return seam.GoalTarget{}, fmt.Errorf("read committed goal successor: %w", err)
		}
		// Follow the chat the goal's conversation actually continues into. Only a committed rollover
		// names a successor; one still being prepared leaves the goal in the chat it is in now.
		if rollover.Successor == nil || rollover.Successor.ConversationID == "" {
			break
		}
		if rollover.Successor.StandingAgentID != standing {
			return seam.GoalTarget{}, fmt.Errorf("the goal's chat %s continues into a chat of another agent", current.ConversationID)
		}
		if seen[rollover.Successor.ConversationID] {
			slog.Default().Warn("goal target successor chain returns to a chat already walked", "module", "goals",
				"conversation_id", current.ConversationID, "returns_to", rollover.Successor.ConversationID,
				"effect", "the goal follows the chats walked so far")
			break
		}
		links = append(links, seam.GoalTargetSuccessor{RolloverCommandID: rollover.CommandID, Predecessor: rollover.Predecessor, Successor: *rollover.Successor, CommittedAt: rollover.UpdatedAt})
		current = *rollover.Successor
		seen[current.ConversationID] = true
	}
	latest, err := readCoordinate(ctx, current.ConversationID)
	if err != nil {
		if archived != nil && archived(ctx, current.ConversationID) {
			return seam.GoalTarget{}, fmt.Errorf("the goal's chat %s was archived; move the goal to an open chat (Goals, Move to this chat) or unarchive it", current.ConversationID)
		}
		return seam.GoalTarget{}, fmt.Errorf("read current goal target: %w", err)
	}
	if latest.StandingAgentID != standing {
		return seam.GoalTarget{}, fmt.Errorf("the goal's chat %s belongs to another agent", current.ConversationID)
	}
	state := "current"
	if len(links) > 0 {
		state = "committed_successors"
	}
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: latest,
		SuccessorLinks: links, ChainState: state}, nil
}
