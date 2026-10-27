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
func (s *Store) ReadBoardLaneActivityTx(ctx context.Context, _ *ledger.ReadTx, principal, agent seam.OpaqueID, coordinates []seam.ConversationCoordinate) (BoardLaneActivity, error) {
	if principal == "" || agent == "" {
		return BoardLaneActivity{}, fmt.Errorf("conversation: board lane activity identity is incomplete")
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
		head, err := coordinateTx(ctx, nil, coordinate.ConversationID)
		if err != nil {
			return BoardLaneActivity{}, err
		}
		if head.StandingAgentID != agent {
			return BoardLaneActivity{}, fmt.Errorf("conversation: board lane conversation owner mismatch")
		}
		row := boardConversationActivity{id: string(head.ConversationID), agent: string(head.StandingAgentID), generation: head.Generation}
		row.dispatches, row.operations, row.unsettled, err = conversationActivityCounts(ctx, head.ConversationID)
		if err != nil {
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
