package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"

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
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(originID))
	if err != nil {
		return out, err
	}
	defer finish()
	rec, found, err := s.childOrigin(originID)
	if err != nil {
		return out, err
	}
	if !found {
		return out, conversationMissing("worker_roster_origin_missing")
	}
	identity, revision := rec.Admission.Producer, rec.Admission.ProducerRevision
	if identity.PrincipalID == "" {
		return out, admissionProtocol("worker_roster_principal_unknown", "This retained worker has no saved principal. Inspect its assignment before stopping it.")
	}
	if identity.PrincipalID != principal {
		return out, conversationMissing("worker_roster_origin_missing")
	}
	if !validWorkerRosterAdmission(rec.Admission) || rec.Admission.WorkOriginID != originID {
		return out, admissionProtocol("worker_roster_producer_identity", "This worker's saved producer identity is incomplete or inconsistent.")
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(originID))
	if err != nil {
		return out, fmt.Errorf("read retained worker assignment: %w", err)
	}
	if archived {
		return out, admissionConflict("worker_roster_child_archived", "This worker assignment is archived. Unarchive it before requesting Stop.")
	}
	var retained childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &retained) != nil || !reflect.DeepEqual(retained.Admission, rec.Admission) {
		return out, admissionProtocol("worker_roster_retained_identity", "This worker's retained assignment differs from its loaded identity. Refresh and inspect it before stopping.")
	}
	// A child of an earlier run whose job had ended has nothing running to
	// stop; its record keeps how it ended.
	if state, finished := s.childFinishedAtStart(originID); finished {
		childLog(s).Info("conversation.child.stop_already_finished", "module", "conversation", "child_work_origin_id", originID, "job_state", state,
			"effect", "nothing stopped; the child's record is unchanged")
		return seam.WorkerRosterStopReply{Disposition: "already_finished"}, nil
	}
	producer, err := s.openWorkerRosterProducer(ctx, identity)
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
