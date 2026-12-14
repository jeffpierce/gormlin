package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// rolloverSettlementPending: a committed rollover is still setting up its
// successor and moving pending inbox items, or a rollover whose successor fact
// append failed waits for its retry, which reads the predecessor's active
// transcript and writes the same successor (retryPending).
// Caller may hold the lifecycle lease but must not hold hub.mu.
func rolloverSettlementPending(ids ...seam.OpaqueID) bool {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, record := range hub.rollovers {
		if !record.settling && !record.retryPending {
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
