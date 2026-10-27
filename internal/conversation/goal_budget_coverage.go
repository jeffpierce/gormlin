package conversation

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadGoalAcceptedWork(ctx context.Context, query seam.GoalAcceptedWorkQuery) (seam.GoalAcceptedWorkHistory, error) {
	out := seam.GoalAcceptedWorkHistory{ObservedAt: time.Now().UTC()}
	if s == nil || query.GoalID == "" || query.PrincipalID == "" || query.CreatedAt.IsZero() {
		return out, fmt.Errorf("conversation: exact goal work scope is required")
	}
	target := query.Target
	if target.PrincipalID != query.PrincipalID || target.StandingAgentID == "" ||
		(target.ChainState != "original" && target.ChainState != "current" && target.ChainState != "committed_successors") {
		out.Reason = "goal target chain is incomplete"
		return out, nil
	}
	coordinates, complete := targetChainCoordinates(target)
	if !complete {
		out.Reason = "goal target chain differs from its retained links"
		return out, nil
	}
	principal, err := joinPrincipalID(ctx)
	if err != nil {
		return out, err
	}
	if principal != query.PrincipalID {
		out.Reason = "goal principal differs from conversation owner"
		return out, nil
	}
	if err = validateCoverageCoordinate(ctx, nil, target.StandingAgentID, target.Original); err != nil {
		out.Reason = "goal original coordinate is not retained"
		return out, nil
	}
	for _, coordinate := range coordinates {
		if err = validateCoverageCoordinate(ctx, nil, target.StandingAgentID, coordinate); err != nil {
			out.Reason = "goal target coordinate is not retained"
			return out, nil
		}
	}
	if err = validateCoverageTip(ctx, nil, target); err != nil {
		out.Reason = "goal target is no longer the exact current chain"
		return out, nil
	}
	for _, coordinate := range coordinates {
		times, timesErr := joinAcceptedTimes(ctx, coordinate.ConversationID)
		if timesErr != nil {
			return out, timesErr
		}
		for _, acceptedAt := range times {
			if !acceptedAt.Before(query.CreatedAt) {
				out.AcceptedOperationCount++
			}
		}
	}
	out.Complete = true
	out.Reason = "exact target-chain operation history is complete"
	return out, nil
}

func targetChainCoordinates(target seam.GoalTarget) ([]seam.ConversationCoordinate, bool) {
	if !validCoverageCoordinate(target.Original, target.StandingAgentID) || !validCoverageCoordinate(target.Current, target.StandingAgentID) {
		return nil, false
	}
	coordinates := []seam.ConversationCoordinate{target.Original}
	seen := map[seam.OpaqueID]bool{target.Original.ConversationID: true}
	previous := target.Original
	for _, link := range target.SuccessorLinks {
		if link.RolloverCommandID == "" || link.Predecessor.ConversationID != previous.ConversationID ||
			link.Predecessor.StandingAgentID != target.StandingAgentID || !validCoverageCoordinate(link.Successor, target.StandingAgentID) ||
			seen[link.Successor.ConversationID] {
			return nil, false
		}
		coordinates = append(coordinates, link.Successor)
		previous = link.Successor
		seen[link.Successor.ConversationID] = true
	}
	if previous.ConversationID != target.Current.ConversationID || previous.StandingAgentID != target.Current.StandingAgentID {
		return nil, false
	}
	coordinates[len(coordinates)-1] = target.Current
	return coordinates, true
}

func validCoverageCoordinate(coordinate seam.ConversationCoordinate, standing seam.OpaqueID) bool {
	return coordinate.ConversationID != "" && coordinate.StandingAgentID == standing && coordinate.HeadID != "" && coordinate.Generation >= 0
}

type goalCoverageReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func validateCoverageCoordinate(ctx context.Context, _ goalCoverageReader, standing seam.OpaqueID, coordinate seam.ConversationCoordinate) error {
	actualStanding, err := joinStandingAgent(ctx, coordinate.ConversationID)
	if err != nil {
		return err
	}
	if actualStanding != standing {
		return fmt.Errorf("conversation: goal target standing agent changed")
	}
	retained, err := joinHeadRetained(ctx, coordinate)
	if err != nil {
		return err
	}
	if !retained {
		return fmt.Errorf("conversation: goal target head is not retained")
	}
	return nil
}

func validateCoverageTip(ctx context.Context, _ *ledger.ReadTx, target seam.GoalTarget) error {
	latestHead, latestGeneration, err := joinLatestHead(ctx, target.Current.ConversationID)
	if err != nil {
		return err
	}
	if latestHead != target.Current.HeadID || latestGeneration != target.Current.Generation {
		return fmt.Errorf("conversation: goal target tip changed")
	}
	if _, later, err := joinRolloverByPredecessor(ctx, target.Current.ConversationID); err != nil {
		return err
	} else if later {
		return fmt.Errorf("conversation: goal target has a later rollover")
	}
	for _, link := range target.SuccessorLinks {
		if err := validateCoverageCoordinate(ctx, nil, target.StandingAgentID, link.Predecessor); err != nil {
			return fmt.Errorf("conversation: goal rollover predecessor is not retained")
		}
		if err := validateCoverageCoordinate(ctx, nil, target.StandingAgentID, link.Successor); err != nil {
			return fmt.Errorf("conversation: goal rollover successor is not retained")
		}
		command, found, err := joinRolloverByPredecessor(ctx, link.Predecessor.ConversationID)
		if err != nil || !found {
			return fmt.Errorf("conversation: retained goal target link is unavailable")
		}
		rollover, readErr := readContextRolloverTx(ctx, nil, command)
		if readErr != nil || rollover.CommandID != link.RolloverCommandID || rollover.Phase != "committed" || rollover.Successor == nil ||
			rollover.Predecessor != link.Predecessor || *rollover.Successor != link.Successor || !rollover.UpdatedAt.Equal(link.CommittedAt) {
			return fmt.Errorf("conversation: goal target rollover differs from retained link")
		}
	}
	return nil
}

var _ seam.GoalAcceptedWorkReader = (*Store)(nil)
