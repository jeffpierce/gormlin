package conversation

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// BoardLaneActivity is the conversation portion of Board dismissal.
// It reports counts and identity through a digest, never transcript content.
type BoardLaneActivity struct {
	Allowed       bool
	Reason        string
	ActivityToken string
}

const laneActivityBatch = 257

type boardConversationActivity struct {
	generation, dispatches, operations int
}

// ReadBoardLaneActivity reads the exact conversations of a selected lane.
// Retries can put more than one batch on a lane. Sort and deduplicate across
// the entire selection so batch boundaries never enter its dismissal token.
func (s *Store) ReadBoardLaneActivity(ctx context.Context, coordinates []seam.ConversationCoordinate) (BoardLaneActivity, error) {
	ordered := slices.Clone(coordinates)
	slices.SortFunc(ordered, func(a, b seam.ConversationCoordinate) int {
		return cmp.Compare(a.ConversationID, b.ConversationID)
	})
	for i, c := range ordered {
		if c.ConversationID == "" || c.Generation < 0 {
			return BoardLaneActivity{}, fmt.Errorf("conversation: board lane conversation identity is invalid")
		}
		if i > 0 && ordered[i-1].ConversationID == c.ConversationID && ordered[i-1].StandingAgentID != c.StandingAgentID {
			return BoardLaneActivity{}, fmt.Errorf("conversation: board lane conversation has conflicting agents")
		}
	}
	ordered = slices.CompactFunc(ordered, func(a, b seam.ConversationCoordinate) bool {
		return a.ConversationID == b.ConversationID
	})
	h := sha256.New()
	out := BoardLaneActivity{Allowed: true, Reason: "settled"}
	for batch := range slices.Chunk(ordered, laneActivityBatch) {
		rows := make(map[string]*boardConversationActivity, len(batch))
		for _, c := range batch {
			if err := ctx.Err(); err != nil {
				return BoardLaneActivity{}, err
			}
			// A finished run can outlive the live catalog entry for its chat.
			head, err := readHistoricalCoordinate(ctx, c.ConversationID)
			if err != nil {
				return BoardLaneActivity{}, err
			}
			if head.StandingAgentID != c.StandingAgentID {
				return BoardLaneActivity{}, fmt.Errorf("conversation: board lane conversation belongs to a different agent")
			}
			rows[string(c.ConversationID)] = &boardConversationActivity{generation: head.Generation}
		}
		if !countLaneActivity(rows) {
			out.Allowed, out.Reason = false, "work_unsettled"
		}
		for _, c := range batch {
			row := rows[string(c.ConversationID)]
			fmt.Fprintf(h, "%s\x00%s\x00%d\x00%d\x00%d\x00", c.ConversationID, c.StandingAgentID, row.generation, row.dispatches, row.operations)
		}
	}
	out.ActivityToken = hex.EncodeToString(h.Sum(nil))
	return out, nil
}

// Count the batch in one pass. No transcript I/O or sorting under the lock.
func countLaneActivity(rows map[string]*boardConversationActivity) bool {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	settled := true
	for _, in := range journal.intents {
		row := rows[in.ConversationID]
		if row == nil {
			continue
		}
		row.dispatches++
		if !in.Active {
			row.operations++
		}
		if in.Active || unsettledOperationState(in.State) {
			settled = false
		}
	}
	return settled
}
