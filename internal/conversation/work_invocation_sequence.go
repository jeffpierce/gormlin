package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readWorkInvocationSequence locates the exact in-process invocation rather
// than treating a later successor as the requested historical attempt.
func readWorkInvocationSequence(ctx context.Context, origin seam.OpaqueID, sequence uint64) (workInvocationStored, uint64, bool, error) {
	var empty workInvocationStored
	work.mu.Lock()
	_, known := work.origins[origin]
	entries := append([]workInvocationStored(nil), work.invocations[origin]...)
	work.mu.Unlock()
	if !known || len(entries) == 0 {
		return empty, 0, false, nil
	}
	seenSequences := make(map[uint64]bool, len(entries))
	seenOperations := make(map[string]bool, len(entries))
	var operation seam.OpaqueID
	var latest uint64
	for _, entry := range entries {
		current := entry.Invocation.Sequence
		if entry.Invocation.WorkOriginID != origin || current == 0 || current <= latest || entry.OperationID == "" || seenSequences[current] || seenOperations[entry.OperationID] {
			return empty, 0, false, journalError(seam.CodeRouteUnavailable, "work_invocation_chain_unknown", "The retained work invocation chain is inconsistent.")
		}
		seenSequences[current], seenOperations[entry.OperationID], latest = true, true, current
		if current == sequence {
			operation = seam.OpaqueID(entry.OperationID)
		}
	}
	if operation == "" {
		return empty, latest, false, nil
	}
	stored, err := readExactWorkInvocation(ctx, origin, operation)
	if err != nil {
		return empty, latest, false, err
	}
	if stored.Invocation.Sequence != sequence || stored.Invocation.Accepted.OperationID != operation {
		return empty, latest, false, journalError(seam.CodeRouteUnavailable, "work_invocation_identity", "The retained work invocation changed during verification.")
	}
	return stored, latest, true, nil
}
