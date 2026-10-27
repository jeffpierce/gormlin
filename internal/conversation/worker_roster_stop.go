package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StopChildForOperator preserves the pre-admission stop authority. Once an
// invocation exists it records an origin fence and returns the latest
// accepted invocation for the bridge's existing exact-operation cancellation.
func (s *Store) StopChildForOperator(ctx context.Context, principal, originID seam.OpaqueID) (seam.WorkerRosterStopReply, error) {
	var out seam.WorkerRosterStopReply
	if principal == "" || !boundedIdentity(string(originID), 512) {
		return out, admissionProtocol("worker_roster_stop_shape", "An exact child origin is required.")
	}
	rec, found, err := s.childOrigin(originID)
	if err != nil {
		return out, err
	}
	if !found {
		return out, conversationMissing("worker_roster_origin_missing")
	}
	identity, revision := rec.Admission.Producer, rec.Admission.ProducerRevision
	if identity.Kind != MessageWorkProducerKind || identity.PrincipalID != principal {
		return out, admissionConflict("worker_roster_principal", "This child origin does not belong to the current operator principal.")
	}
	producer, actual, _, err := s.OpenMessageWorkProducer(ctx, ctx, identity.ResourceID)
	if err != nil {
		return out, err
	}
	if actual != identity {
		return out, producerUnavailable("worker_roster_producer_identity")
	}
	key, err := json.Marshal([]string{"gormlin.child.stop.v1", string(originID)})
	if err != nil {
		return out, err
	}
	digest := sha256.Sum256(key)
	return s.StopChildWork(ctx, producer, seam.ChildStopCommand{CommandID: seam.OpaqueID(fmt.Sprintf("%x", digest)), ChildWorkOriginID: originID, ProducerRevision: revision})
}
