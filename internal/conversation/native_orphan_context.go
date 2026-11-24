package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// abandonedRequests tracks completion of each process-local abandonment.
type nativeAbandonRequest struct {
	digest    [32]byte
	qualified bool
	complete  bool
}

var abandonedRequests = map[seam.OpaqueID]nativeAbandonRequest{}

func recordNativeAbandon(reply seam.NativeOrphanReleaseReply, digest [32]byte) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.abandoned[reply.OperationID] = reply
	abandonedRequests[reply.OperationID] = nativeAbandonRequest{digest: digest, qualified: true}
}

func completedNativeAbandonment(operationID seam.OpaqueID) (seam.NativeOrphanReleaseReply, bool) {
	live.mu.Lock()
	defer live.mu.Unlock()
	reply, found := live.abandoned[operationID]
	record := abandonedRequests[operationID]
	return reply, found && record.qualified && record.complete
}

func readNativeAbandonAction(_ context.Context, sourceOperationID, receiptID seam.OpaqueID) (seam.NativeOrphanReleaseReply, error) {
	reply, found := completedNativeAbandonment(sourceOperationID)
	if !found || reply.ReceiptID != receiptID {
		return seam.NativeOrphanReleaseReply{}, orphanHeld("native_abandon_receipt_missing", "The retained native abandonment action is unavailable.")
	}
	return reply, nil
}

// readNativeAbandonContext returns the abandonment of the conversation's
// current head, if one was recorded.
func readNativeAbandonContext(_ context.Context, conversationID, headID string, generation int) (*seam.NativeAbandonContext, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	var newest *seam.NativeOrphanReleaseReply
	for _, reply := range live.abandoned {
		reply := reply
		if reply.ConversationID != seam.OpaqueID(conversationID) {
			continue
		}
		if newest == nil || reply.CreatedAt.After(newest.CreatedAt) {
			newest = &reply
		}
	}
	if newest == nil {
		return nil, nil
	}
	value := newest.Context
	if value.HeadID != seam.OpaqueID(headID) || value.Generation != generation {
		return nil, nil
	}
	return &value, nil
}
