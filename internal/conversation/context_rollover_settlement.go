package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// Caller may hold the lifecycle lease but must not hold hub.mu.
func rolloverSettlementPending(ids ...seam.OpaqueID) bool {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, record := range hub.rollovers {
		if !record.settling && record.pendingErr == nil {
			continue
		}
		for _, id := range ids {
			if record.view.Predecessor.ConversationID == id || (record.view.Successor != nil && record.view.Successor.ConversationID == id) ||
				(record.pendingFact != nil && record.pendingFact.View.Successor != nil && record.pendingFact.View.Successor.ConversationID == id) {
				return true
			}
		}
	}
	return false
}
