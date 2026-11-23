package message

import "github.com/jeffpierce/gormlin/internal/seam"

// Reservation and synchronous Send admission share one short critical section.
// Provider reads never hold mu; a busy conversation refuses admission promptly
// while sibling conversations and the cancel/diagnostic lanes keep running.
func (a *Authority) reserveRecovery(conversationID seam.OpaqueID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.recoveryReservations[conversationID] {
		return false
	}
	for _, op := range a.inFlight {
		if op.conversationID == conversationID {
			return false
		}
	}
	if a.recoveryReservations == nil {
		a.recoveryReservations = map[seam.OpaqueID]bool{}
	}
	a.recoveryReservations[conversationID] = true
	return true
}

func (a *Authority) releaseRecovery(conversationID seam.OpaqueID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.recoveryReservations, conversationID)
}

func (a *Authority) admitAgainstRecovery(op *opState) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.recoveryReservations[op.conversationID] {
		return false
	}
	// Journal-backed authorities have a durable reservation as the final
	// cross-host fence, but this local check keeps same-host sends prompt and
	// prevents two workers from racing the same conversation before that fence.
	if a.journal != nil {
		for _, active := range a.inFlight {
			if active.conversationID == op.conversationID {
				return false
			}
		}
	}
	a.inFlight[op.operationID] = op
	a.poolOwnerRevision++
	return true
}

// releaseUndispatched removes a local reservation made before queueing. It is
// used when journal admission refuses the job; terminal dispatch release
// remains finalize's responsibility.
func (a *Authority) releaseUndispatched(op *opState) {
	a.mu.Lock()
	_, found := a.inFlight[op.operationID]
	if found {
		delete(a.inFlight, op.operationID)
		a.poolOwnerRevision++
	}
	a.mu.Unlock()
	if found {
		a.notifyWork(op.conversationID)
	}
}
