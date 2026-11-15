package conversation

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// If a later known link is unavailable, no predecessor may treat the omitted
// link as the end of its chain. Walk backwards without inventing any edge.
func (r *retainedRolloverIndex) propagatePredecessorIssues() {
	parents := make(map[seam.OpaqueID][]seam.OpaqueID)
	for _, entry := range r.facts {
		v := entry.fact.View
		parents[v.Successor.ConversationID] = append(parents[v.Successor.ConversationID], v.Predecessor.ConversationID)
	}
	queue := make([]seam.OpaqueID, 0, len(r.issues))
	for id := range r.issues {
		queue = append(queue, id)
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, parent := range parents[id] {
			if r.issues[parent] != nil {
				continue
			}
			r.issues[parent] = fmt.Errorf("rollover successor %s cannot be verified: %w", id, r.issues[id])
			queue = append(queue, parent)
		}
	}
}
