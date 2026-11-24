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
	if !boundedIdentity(string(principal), 512) || !boundedIdentity(string(originID), 512) {
		return out, admissionProtocol("worker_roster_stop_shape", "An exact operator principal and child origin are required.")
	}
	if s == nil || s.homes == nil || s.homes.Jobs == nil {
		return out, producerUnavailable("worker_roster_jobs_unavailable")
	}
	st, err := s.childStateEntry()
	if err != nil {
		return out, err
	}
	admission, live := s.liveChildStopAdmission(st, originID)
	var assignment childStopAssignment
	if !live {
		assignment, err = s.readChildStopAssignment(st, originID)
		if err != nil {
			return out, err
		}
		if assignment.archived {
			return out, admissionConflict("worker_roster_child_archived", "This worker assignment is archived. Unarchive it before requesting Stop.")
		}
		admission = assignment.admission
	}
	identity, revision := admission.Producer, admission.ProducerRevision
	if identity.PrincipalID == "" {
		return out, admissionProtocol("worker_roster_principal_unknown", "This retained worker has no saved principal. Inspect its assignment before stopping it.")
	}
	if identity.PrincipalID != principal {
		return out, conversationMissing("worker_roster_origin_missing")
	}
	if !validWorkerRosterAdmission(admission) || admission.WorkOriginID != originID {
		return out, admissionProtocol("worker_roster_producer_identity", "This worker's saved producer identity is incomplete or inconsistent.")
	}
	// Earlier terminal children have no operation in this process.
	if !live && assignment.boot && childJobStateFinished(assignment.state) {
		childLog(s).Info("conversation.child.stop_already_finished", "module", "conversation", "child_work_origin_id", originID, "job_state", assignment.state,
			"effect", "nothing stopped; the child's record is unchanged")
		return seam.WorkerRosterStopReply{Disposition: "already_finished"}, nil
	}
	var producer *WorkProducer
	if live && identity.Kind == MessageWorkProducerKind {
		producer, _, err = s.openLiveChildMessageProducer(ctx, ctx, identity.ResourceID, admission)
	} else {
		producer, err = s.openWorkerRosterProducer(ctx, identity)
	}
	if err != nil {
		return out, err
	}
	key, err := json.Marshal([]string{"gormlin.child.stop.v1", string(originID)})
	if err != nil {
		return out, err
	}
	digest := sha256.Sum256(key)
	return s.StopChildWork(ctx, producer, seam.ChildStopCommand{CommandID: seam.OpaqueID(fmt.Sprintf("%x", digest)), ChildWorkOriginID: originID, ProducerRevision: revision})
}
