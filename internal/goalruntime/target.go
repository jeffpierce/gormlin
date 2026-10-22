package goalruntime

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lineageReader interface {
	ReadContextSuccessor(context.Context, seam.OpaqueID) (seam.ContextRollover, error)
	ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
}

type lineageWriterReader interface {
	ReadContextSuccessorTx(context.Context, *ledger.WriteTx, seam.OpaqueID) (seam.ContextRollover, error)
	ReadConversationCoordinateTx(context.Context, *ledger.WriteTx, seam.OpaqueID) (seam.ConversationCoordinate, error)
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
	return resolveGoalTarget(ctx, principal, standing, original,
		r.reader.ReadContextSuccessor, r.reader.ReadConversationCoordinate)
}

func (r targetResolver) ResolveGoalTargetTx(ctx context.Context, tx *ledger.WriteTx, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	reader, ok := r.reader.(lineageWriterReader)
	if !ok {
		return seam.GoalTarget{}, fmt.Errorf("goal target writer reader is unavailable")
	}
	return resolveGoalTarget(ctx, principal, standing, original,
		func(ctx context.Context, id seam.OpaqueID) (seam.ContextRollover, error) {
			return reader.ReadContextSuccessorTx(ctx, tx, id)
		},
		func(ctx context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
			return reader.ReadConversationCoordinateTx(ctx, tx, id)
		})
}

func resolveGoalTarget(ctx context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate,
	readSuccessor func(context.Context, seam.OpaqueID) (seam.ContextRollover, error), readCoordinate func(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)) (seam.GoalTarget, error) {
	if principal == "" || standing == "" || original.ConversationID == "" || original.StandingAgentID != standing {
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
		if rollover.CommandID == "" {
			break
		}
		if rollover.Phase != "committed" || rollover.Successor == nil ||
			rollover.Predecessor.ConversationID != current.ConversationID || rollover.Predecessor.StandingAgentID != standing ||
			rollover.Successor.ConversationID == "" || rollover.Successor.StandingAgentID != standing || seen[rollover.Successor.ConversationID] {
			return seam.GoalTarget{}, fmt.Errorf("goal target successor chain is not an exact committed chain")
		}
		links = append(links, seam.GoalTargetSuccessor{RolloverCommandID: rollover.CommandID, Predecessor: rollover.Predecessor, Successor: *rollover.Successor, CommittedAt: rollover.UpdatedAt})
		current = *rollover.Successor
		seen[current.ConversationID] = true
	}
	latest, err := readCoordinate(ctx, current.ConversationID)
	if err != nil {
		return seam.GoalTarget{}, fmt.Errorf("read current goal target: %w", err)
	}
	if latest.ConversationID != current.ConversationID || latest.StandingAgentID != standing {
		return seam.GoalTarget{}, fmt.Errorf("current goal target identity changed")
	}
	state := "current"
	if len(links) > 0 {
		state = "committed_successors"
	}
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: latest,
		SuccessorLinks: links, ChainState: state}, nil
}
