package conversation

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxQueuePositions turns each item's oldest queue occurrence into the
// position the original forward restore assigned when it first saw that ID.
func inboxQueuePositions(newestFirst bool, oldestOrdinal map[seam.OpaqueID]int, forwardOrder []seam.OpaqueID,
	latestEpoch map[seam.OpaqueID]seam.OpaqueID) (map[string]int, map[string]int) {
	order := forwardOrder
	if newestFirst {
		order = make([]seam.OpaqueID, 0, len(oldestOrdinal))
		for id := range oldestOrdinal {
			order = append(order, id)
		}
		sort.Slice(order, func(i, j int) bool { return oldestOrdinal[order[i]] > oldestOrdinal[order[j]] })
	}
	positions := make(map[string]int, len(order))
	epochs := make(map[string]int)
	for position, id := range order {
		positions[string(id)] = position
		if epoch := latestEpoch[id]; epoch != "" {
			if _, seen := epochs[string(epoch)]; !seen {
				epochs[string(epoch)] = position
			}
		}
	}
	return positions, epochs
}
