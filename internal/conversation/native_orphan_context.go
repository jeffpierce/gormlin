package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// abandonedRequests keeps the inspect request each local abandonment was made
// with, keyed by the abandoned operation. Like the abandonment itself it lasts
// only as long as this process.
type nativeAbandonRequest struct {
	inspect   seam.OrphanInspectRequest
	digest    [32]byte
	qualified bool
	complete  bool
}

var abandonedRequests = map[seam.OpaqueID]nativeAbandonRequest{}

func recordNativeAbandon(reply seam.NativeOrphanReleaseReply, request seam.OrphanInspectRequest, digest [32]byte) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.abandoned[reply.OperationID] = reply
	abandonedRequests[reply.OperationID] = nativeAbandonRequest{inspect: request, digest: digest, qualified: true}
}

// readNativeAbandonAction returns the abandonment recorded for the source
// operation when its receipt is the one asked for.
func readNativeAbandonAction(_ context.Context, sourceOperationID, _ seam.OpaqueID) (seam.NativeOrphanReleaseReply, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	reply, ok := live.abandoned[sourceOperationID]
	if !ok {
		return seam.NativeOrphanReleaseReply{}, orphanHeld("native_abandon_receipt_missing", "The retained native abandonment action is unavailable.")
	}
	return reply, nil
}

// readNativeAbandonRequest returns the recovery actor's inspect request the
// abandonment was made with. The observation id is no longer a key: one source
// operation has at most one abandonment.
func readNativeAbandonRequest(_ context.Context, _ string, base seam.OrphanReleaseReply) (seam.OrphanInspectRequest, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	request, ok := abandonedRequests[base.OperationID]
	if !ok {
		return seam.OrphanInspectRequest{}, orphanHeld("native_abandon_request_invalid", "The retained recovery request does not name this original operation.")
	}
	return request.inspect, nil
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
