package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadGoalAcceptedWork(ctx context.Context, query seam.GoalAcceptedWorkQuery) (seam.GoalAcceptedWorkHistory, error) {
	out := seam.GoalAcceptedWorkHistory{ObservedAt: time.Now().UTC()}
	if s == nil || query.GoalID == "" {
		return out, fmt.Errorf("conversation: exact goal work scope is required")
	}
	target := query.Target
	if target.StandingAgentID == "" ||
		(target.ChainState != "original" && target.ChainState != "current" && target.ChainState != "committed_successors") {
		out.Reason = "goal target chain is incomplete"
		return out, nil
	}
	coordinates, complete := targetChainCoordinates(target)
	if !complete {
		out.Reason = "goal target chain differs from its retained links"
		return out, nil
	}
	conversationIDs := make([]seam.OpaqueID, len(coordinates))
	for i, coordinate := range coordinates {
		conversationIDs[i] = coordinate.ConversationID
	}
	unlock := lockAcceptedWork(conversationIDs...)
	defer unlock()
	err := validateCoverageCoordinate(ctx, target.StandingAgentID, target.Original)
	if err != nil {
		out.Reason = "goal original coordinate is not retained"
		return out, nil
	}
	for _, coordinate := range coordinates {
		if err = validateCoverageCoordinate(ctx, target.StandingAgentID, coordinate); err != nil {
			out.Reason = "goal target coordinate is not retained"
			return out, nil
		}
	}
	if err = validateCoverageTip(ctx, target); err != nil {
		out.Reason = "goal target is no longer the exact current chain"
		return out, nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		out.Reason = "durable conversation admission history is unavailable"
		return out, nil
	}
	operations := make(map[string]goalAcceptedOperation)
	if query.StartToken != "" {
		before := make(map[string]bool)
		var coverageErr error
		for index, coordinate := range coordinates {
			if index == 0 {
				coordinate = target.Original
			}
			if coverageErr = coveredGoalAdmissions(ctx, files, coordinate, query.GoalID, query.StartToken, index == 0, operations, before); coverageErr != nil {
				break
			}
		}
		if coverageErr == nil {
			// A journal intent whose durable write failed is still conservative
			// evidence unless it is known to precede the goal start marker.
			for _, in := range intentsWhere(func(in *dispatchIntent) bool {
				for _, coordinate := range coordinates {
					if in.ConversationID == string(coordinate.ConversationID) {
						return true
					}
				}
				return false
			}) {
				if !before[in.OperationID] {
					operations[in.OperationID] = goalAcceptedOperation{conversation: in.ConversationID}
				}
			}
			// The rollover owner may publish after this check; the observation
			// time precedes the check rather than claiming the later instant.
			observedAt := time.Now().UTC()
			if err = validateCoverageTip(ctx, target); err == nil {
				out.Complete, out.AcceptedOperationCount, out.ObservedAt = true, uint64(len(operations)), observedAt
				out.Reason = "exact target-chain admission history is covered by its durable start"
				return out, nil
			}
			coverageErr = err
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		s.log.Warn("goal.accepted_work.coverage_unavailable", "module", "conversation", "goal_id", query.GoalID,
			"cause_type", fmt.Sprintf("%T", coverageErr), "cause", coverageErr.Error())
		operations = make(map[string]goalAcceptedOperation)
	}
	// Without the start marker, the goal's place in its chat is the head it was
	// created on: an admission accepted at that conversation generation or later
	// came after it, whatever its wall-clock time. A successor chat began after.
	since := int64(target.Original.Generation)
	readFailed := false
	for index, coordinate := range coordinates {
		from := int64(0)
		if index == 0 {
			from = since
		}
		if err := collectGoalAdmissions(ctx, files, coordinate.ConversationID, from, operations); err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			readFailed = true
			s.log.Warn("goal.accepted_work.history_incomplete", "module", "conversation", "goal_id", query.GoalID,
				"conversation_id", coordinate.ConversationID, "cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
		}
	}
	// The process journal can contain an accepted intent before its transcript
	// admission has been published. Merge it by operation identity so that
	// an admission already in both sources is counted once.
	for _, in := range intentsWhere(func(in *dispatchIntent) bool {
		for _, coordinate := range coordinates {
			if in.ConversationID == string(coordinate.ConversationID) {
				return true
			}
		}
		return false
	}) {
		if in.ConversationID == string(target.Original.ConversationID) && in.ExpectedGeneration < since {
			continue
		}
		if _, seen := operations[in.OperationID]; !seen {
			operations[in.OperationID] = goalAcceptedOperation{conversation: in.ConversationID}
		}
	}
	out.AcceptedOperationCount = uint64(len(operations))
	// Old transcript formats have no durable coverage watermark. A missing
	// admission is not proof that no operation was accepted, even if every
	// retained line was read. Do not make a complete-zero budget claim.
	out.Reason = "the transcript does not establish complete historical admission coverage"
	if readFailed {
		out.Reason = "durable conversation admission history could not be read completely"
	}
	s.log.Debug("goal.accepted_work.observed", "module", "conversation", "goal_id", query.GoalID,
		"target_conversations", len(coordinates), "counted_from_generation", since, "accepted_operations", out.AcceptedOperationCount,
		"complete", out.Complete, "reason", out.Reason)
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

func validateCoverageCoordinate(ctx context.Context, standing seam.OpaqueID, coordinate seam.ConversationCoordinate) error {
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

func validateCoverageTip(ctx context.Context, target seam.GoalTarget) error {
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
		if err := validateCoverageCoordinate(ctx, target.StandingAgentID, link.Predecessor); err != nil {
			return fmt.Errorf("conversation: goal rollover predecessor is not retained")
		}
		if err := validateCoverageCoordinate(ctx, target.StandingAgentID, link.Successor); err != nil {
			return fmt.Errorf("conversation: goal rollover successor is not retained")
		}
		command, found, err := joinRolloverByPredecessor(ctx, link.Predecessor.ConversationID)
		if err != nil || !found {
			return fmt.Errorf("conversation: retained goal target link is unavailable")
		}
		rollover, readErr := readContextRollover(ctx, command)
		if readErr != nil || rollover.CommandID != link.RolloverCommandID || rollover.Phase != "committed" || rollover.Successor == nil ||
			rollover.Predecessor != link.Predecessor || *rollover.Successor != link.Successor || !rollover.UpdatedAt.Equal(link.CommittedAt) {
			return fmt.Errorf("conversation: goal target rollover differs from retained link")
		}
	}
	return nil
}

var _ seam.GoalAcceptedWorkReader = (*Store)(nil)
