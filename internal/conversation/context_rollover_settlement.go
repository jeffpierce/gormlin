package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// rolloverSettlementPending: a committed rollover is still setting up its
// successor and moving pending inbox items. A rollover whose fact append
// failed holds nothing: the predecessor stays live until the retry commits.
// Caller may hold the lifecycle lease but must not hold hub.mu.
func rolloverSettlementPending(ids ...seam.OpaqueID) bool {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, record := range hub.rollovers {
		if !record.settling {
			continue
		}
		for _, id := range ids {
			if record.view.Predecessor.ConversationID == id || (record.view.Successor != nil && record.view.Successor.ConversationID == id) {
				return true
			}
		}
	}
	return false
}
