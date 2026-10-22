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
	if s == nil || s.ledger == nil || query.GoalID == "" || query.PrincipalID == "" || query.CreatedAt.IsZero() {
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
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	var principal string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return out, err
	}
	if principal != string(query.PrincipalID) {
		out.Reason = "goal principal differs from conversation owner"
		return out, nil
	}
	if err = validateCoverageCoordinate(ctx, tx, target.StandingAgentID, target.Original); err != nil {
		out.Reason = "goal original coordinate is not retained"
		return out, nil
	}
	for _, coordinate := range coordinates {
		if err = validateCoverageCoordinate(ctx, tx, target.StandingAgentID, coordinate); err != nil {
			out.Reason = "goal target coordinate is not retained"
			return out, nil
		}
	}
	if err = validateCoverageTip(ctx, tx, target); err != nil {
		out.Reason = "goal target is no longer the exact current chain"
		return out, nil
	}
	for _, coordinate := range coordinates {
		rows, queryErr := tx.Query(ctx, `SELECT accepted_at FROM dispatch_intents WHERE conversation_id=?`, string(coordinate.ConversationID))
		if queryErr != nil {
			return out, queryErr
		}
		for rows.Next() {
			var stamp string
			if queryErr = rows.Scan(&stamp); queryErr != nil {
				rows.Close()
				return out, queryErr
			}
			acceptedAt, parseErr := time.Parse(time.RFC3339Nano, stamp)
			if parseErr != nil {
				rows.Close()
				return out, fmt.Errorf("conversation: accepted operation timestamp is invalid")
			}
			if !acceptedAt.Before(query.CreatedAt) {
				out.AcceptedOperationCount++
			}
		}
		queryErr = rows.Err()
		rows.Close()
		if queryErr != nil {
			return out, queryErr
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

func validateCoverageCoordinate(ctx context.Context, query goalCoverageReader, standing seam.OpaqueID, coordinate seam.ConversationCoordinate) error {
	var actualStanding string
	if err := query.QueryRow(ctx, `SELECT standing_agent_id FROM conversations WHERE conversation_id=?`, string(coordinate.ConversationID)).Scan(&actualStanding); err != nil {
		return err
	}
	if actualStanding != string(standing) {
		return fmt.Errorf("conversation: goal target standing agent changed")
	}
	var retained int
	if err := query.QueryRow(ctx, `SELECT count(*) FROM conversation_heads WHERE conversation_id=? AND head_id=? AND generation=?`,
		string(coordinate.ConversationID), string(coordinate.HeadID), coordinate.Generation).Scan(&retained); err != nil {
		return err
	}
	if retained != 1 {
		return fmt.Errorf("conversation: goal target head is not retained")
	}
	return nil
}

func validateCoverageTip(ctx context.Context, tx *ledger.ReadTx, target seam.GoalTarget) error {
	var latestHead string
	var latestGeneration int
	if err := tx.QueryRow(ctx, `SELECT head_id,generation FROM conversation_heads WHERE conversation_id=? ORDER BY generation DESC LIMIT 1`,
		string(target.Current.ConversationID)).Scan(&latestHead, &latestGeneration); err != nil {
		return err
	}
	if latestHead != string(target.Current.HeadID) || latestGeneration != target.Current.Generation {
		return fmt.Errorf("conversation: goal target tip changed")
	}
	var successor string
	err := tx.QueryRow(ctx, `SELECT command_id FROM conversation_context_rollovers WHERE predecessor_conversation_id=?`, string(target.Current.ConversationID)).Scan(&successor)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil {
		return fmt.Errorf("conversation: goal target has a later rollover")
	}
	for _, link := range target.SuccessorLinks {
		if err := validateCoverageCoordinate(ctx, tx, target.StandingAgentID, link.Predecessor); err != nil {
			return fmt.Errorf("conversation: goal rollover predecessor is not retained")
		}
		if err := validateCoverageCoordinate(ctx, tx, target.StandingAgentID, link.Successor); err != nil {
			return fmt.Errorf("conversation: goal rollover successor is not retained")
		}
		var command string
		err = tx.QueryRow(ctx, `SELECT command_id FROM conversation_context_rollovers WHERE predecessor_conversation_id=?`, string(link.Predecessor.ConversationID)).Scan(&command)
		if err != nil {
			return fmt.Errorf("conversation: retained goal target link is unavailable")
		}
		rollover, readErr := readContextRolloverTx(ctx, tx, seam.OpaqueID(command))
		if readErr != nil || rollover.CommandID != link.RolloverCommandID || rollover.Phase != "committed" || rollover.Successor == nil ||
			rollover.Predecessor != link.Predecessor || *rollover.Successor != link.Successor || !rollover.UpdatedAt.Equal(link.CommittedAt) {
			return fmt.Errorf("conversation: goal target rollover differs from retained link")
		}
	}
	return nil
}

var _ seam.GoalAcceptedWorkReader = (*Store)(nil)
