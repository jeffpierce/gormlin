package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StopChildForOperator preserves the pre-admission stop authority. Once an
// invocation exists it records a durable origin fence and returns the latest
// accepted invocation for the bridge's existing exact-operation cancellation.
func (s *Store) StopChildForOperator(ctx context.Context, principal, originID seam.OpaqueID) (seam.WorkerRosterStopReply, error) {
	var out seam.WorkerRosterStopReply
	if principal == "" || !boundedIdentity(string(originID), 512) {
		return out, admissionProtocol("worker_roster_stop_shape", "An exact child origin is required.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	var kind string
	var identity seam.WorkProducerIdentity
	var commandID seam.OpaqueID
	var revision int64
	err = tx.QueryRow(ctx, `SELECT producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,command_id,producer_revision
	 FROM work_origins WHERE work_origin_id=? AND origin_kind='child'`, originID).Scan(&kind, &identity.ResourceID, &identity.PrincipalID, &identity.StandingAgentID, &identity.ConversationID, &commandID, &revision)
	tx.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("worker_roster_origin_missing")
	}
	if err != nil {
		return out, err
	}
	identity.Kind = kind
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
