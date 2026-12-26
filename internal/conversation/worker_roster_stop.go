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
	// Earlier terminal children have no operation in this process.
	if !live && assignment.finishedBeforeRestart() {
		return s.finishedChildStop(originID, assignment), nil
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

func (a childStopAssignment) finishedBeforeRestart() bool {
	return a.boot && childJobStateFinished(a.state)
}

func (s *Store) finishedChildStop(origin seam.OpaqueID, a childStopAssignment) seam.WorkerRosterStopReply {
	childLog(s).Info("conversation.child.stop_already_finished", "module", "conversation", "child_work_origin_id", origin, "job_state", a.state,
		"effect", "nothing stopped; the child's record is unchanged")
	return seam.WorkerRosterStopReply{Disposition: "already_finished"}
}

// StopGoalChild handles a goal that still tracks a coordinator while its own
// children finish. After restart, the original parent no longer has a live
// dispatch. A finished assignment needs no control capability or new Stop.
func (s *Store) StopGoalChild(ctx, lifetime context.Context, parent, origin, commandID seam.OpaqueID) (seam.WorkerRosterStopReply, error) {
	if _, present := dispatchIntentFor(string(parent)); !present && !workInvocationPresent(origin) {
		st, err := s.childStateEntry()
		if err != nil {
			return seam.WorkerRosterStopReply{}, err
		}
		a, err := s.readChildStopAssignment(st, origin)
		if err != nil {
			return seam.WorkerRosterStopReply{}, err
		}
		owner := a.admission.Producer
		// A DAG task belongs to its run, not the message that launched the run.
		// Only observe settled assignments here; live tasks stop through the run.
		direct := owner.Kind == MessageWorkProducerKind && owner.ResourceID == parent
		if a.boot && a.interrupted && (direct || owner.Kind == seam.DAGRunWorkProducerKind) {
			return seam.WorkerRosterStopReply{Disposition: "interrupted"}, nil
		}
		if direct && a.finishedBeforeRestart() {
			return s.finishedChildStop(origin, a), nil
		}
	}
	producer, _, err := s.OpenChildMessageProducer(ctx, lifetime, parent, origin)
	if err != nil {
		return seam.WorkerRosterStopReply{}, err
	}
	return s.StopChildWorkForOrigin(ctx, producer, commandID, origin)
}
