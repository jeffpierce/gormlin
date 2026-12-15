package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// readWorkInvocationSequence returns the invocation this process recorded for
// the origin at sequence, so a replay answers with the exact request the origin
// already accepted instead of a later successor.
func readWorkInvocationSequence(origin seam.OpaqueID, sequence uint64) (workInvocationStored, bool) {
	work.mu.Lock()
	entries := append([]workInvocationStored(nil), work.invocations[origin]...)
	work.mu.Unlock()
	for _, entry := range entries {
		if entry.Invocation.Sequence == sequence {
			return entry, true
		}
	}
	return workInvocationStored{}, false
}
