package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// BoardLaneActivity is the durable conversation portion of Board dismissal.
// It deliberately reports only bounded provenance, never transcript content.
type BoardLaneActivity struct {
	Allowed       bool
	Reason        string
	ActivityToken string
}

type boardConversationActivity struct {
	id, agent              string
	generation             int
	dispatches, operations int
	unsettled              int
}

// ReadBoardLaneActivityTx verifies the exact conversations retained by one
// selected lane. The caller already owns the read transaction and has checked
// the DAG principal/run scope.
func (s *Store) ReadBoardLaneActivityTx(ctx context.Context, tx *ledger.ReadTx, principal, agent seam.OpaqueID, coordinates []seam.ConversationCoordinate) (BoardLaneActivity, error) {
	if tx == nil || principal == "" || agent == "" {
		return BoardLaneActivity{}, fmt.Errorf("conversation: board lane activity identity is incomplete")
	}
	var savedPrincipal string
	if err := tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&savedPrincipal); err != nil {
		return BoardLaneActivity{}, err
	}
	if savedPrincipal != string(principal) {
		return BoardLaneActivity{}, fmt.Errorf("conversation: board lane principal does not match catalog principal")
	}
	if len(coordinates) > 257 {
		return BoardLaneActivity{}, fmt.Errorf("conversation: board lane conversation bound exceeded")
	}
	ordered := append([]seam.ConversationCoordinate(nil), coordinates...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ConversationID < ordered[j].ConversationID })
	seen := make(map[seam.OpaqueID]struct{}, len(ordered))
	rows := make([]boardConversationActivity, 0, len(ordered))
	for _, coordinate := range ordered {
		if coordinate.ConversationID == "" || coordinate.StandingAgentID != agent || coordinate.Generation < 0 {
			return BoardLaneActivity{}, fmt.Errorf("conversation: board lane conversation identity is invalid")
		}
		if _, ok := seen[coordinate.ConversationID]; ok {
			continue
		}
		seen[coordinate.ConversationID] = struct{}{}
		var row boardConversationActivity
		var maxGeneration int
		if err := tx.QueryRow(ctx, `SELECT c.conversation_id,c.standing_agent_id,MAX(h.generation)
			FROM conversations c JOIN conversation_heads h ON h.conversation_id=c.conversation_id
			WHERE c.conversation_id=? GROUP BY c.conversation_id,c.standing_agent_id`, string(coordinate.ConversationID)).
			Scan(&row.id, &row.agent, &maxGeneration); err != nil {
			return BoardLaneActivity{}, err
		}
		if row.agent != string(agent) || maxGeneration < 0 {
			return BoardLaneActivity{}, fmt.Errorf("conversation: board lane conversation owner mismatch")
		}
		row.generation = maxGeneration
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dispatch_intents WHERE conversation_id=?", row.id).Scan(&row.dispatches); err != nil {
			return BoardLaneActivity{}, err
		}
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM operations WHERE conversation_id=?", row.id).Scan(&row.operations); err != nil {
			return BoardLaneActivity{}, err
		}
		if err := tx.QueryRow(ctx, `SELECT
			(SELECT COUNT(*) FROM dispatch_intents WHERE conversation_id=? AND active=1)+
			(SELECT COUNT(*) FROM operations WHERE conversation_id=? AND state IN ('pending','accepted','cancelling','held','uncertain'))`, row.id, row.id).Scan(&row.unsettled); err != nil {
			return BoardLaneActivity{}, err
		}
		rows = append(rows, row)
	}
	var tokenInput string
	for _, row := range rows {
		tokenInput += fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%d\x00", row.id, row.agent, row.generation, row.dispatches, row.operations)
	}
	digest := sha256.Sum256([]byte(tokenInput))
	return BoardLaneActivity{Allowed: allSettled(rows), Reason: activityReason(rows), ActivityToken: hex.EncodeToString(digest[:])}, nil
}

func allSettled(rows []boardConversationActivity) bool {
	for _, row := range rows {
		if row.unsettled != 0 {
			return false
		}
	}
	return true
}

func activityReason(rows []boardConversationActivity) string {
	if !allSettled(rows) {
		return "work_unsettled"
	}
	return "settled"
}
