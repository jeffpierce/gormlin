package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// enrollWorkExecutionTx persists enrollment on a caller-owned writer. The
// child admission join uses this to close the origin/enrollment crash gap.
func (s *Store) enrollWorkExecutionTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, command seam.WorkExecutionEnroll) (seam.WorkExecutionEnrollment, error) {
	var out seam.WorkExecutionEnrollment
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return out, err
	}
	digest, body, err := executionEnrollDigest(command)
	if err != nil {
		return out, err
	}
	var frozen struct {
		Action  string                   `json:"action"`
		Command seam.WorkExecutionEnroll `json:"command"`
	}
	if err = json.Unmarshal(body, &frozen); err != nil {
		return out, err
	}
	command = frozen.Command
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	work.mu.Lock()
	existing, exists := work.enrollments[command.WorkOriginID]
	work.mu.Unlock()
	if exists && existing.key == key {
		previous := existing.enrollment
		if previous.RequestDigest != digest && !sameExecutionEnrollmentIntent(previous.Command, command) {
			return out, admissionConflict("execution_enrollment_changed", "This work execution enrollment already has a different request.")
		}
		return previous, nil
	}
	origin, err := (&WorkDispatch{store: s, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: command.WorkOriginID}}).loadOrigin(ctx, nil)
	if err != nil {
		return out, err
	}
	if origin.kind != "child" {
		return out, admissionProtocol("wake_uses_inbox", "Wake input does not enroll in the work executor.")
	}
	originRevision, _ := workOriginRevision(command.WorkOriginID)
	if originRevision != command.ProducerRevision {
		return out, producerUnavailable("execution_producer_revision")
	}
	if origin.kind == "child" && command.ParentBinding == nil && command.ParentRouteModel == nil {
		return out, admissionProtocol("execution_parent_binding", "Child execution requires an explicit parent result binding.")
	}
	if origin.kind == "child" && command.ParentBinding != nil && command.ParentRouteModel != nil {
		return out, admissionProtocol("execution_parent_selection", "Child execution cannot have two parent result selections.")
	}

	if err = producer.validator(ctx, nil, producer.identity, command.ProducerRevision); err != nil {
		return out, err
	}
	principal, err := joinPrincipalID(ctx)
	if err != nil {
		return out, err
	}
	if principal != producer.identity.PrincipalID {
		return out, producerUnavailable("principal_mismatch")
	}
	if err = s.validateWorkSelectionTx(ctx, nil, command.ExpectedConfigRevision, origin.binding, origin.routeModel); err != nil {
		return out, err
	}
	if command.ParentBinding != nil {
		if err = s.validateWorkSelectionTx(ctx, nil, command.ExpectedConfigRevision, *command.ParentBinding, nil); err != nil {
			return out, err
		}
	}
	if command.ParentRouteModel != nil {
		if err = s.validateWorkSelectionTx(ctx, nil, command.ExpectedConfigRevision, seam.WorkBindingIntent{}, command.ParentRouteModel); err != nil {
			return out, err
		}
	}
	now := time.Now().UTC()
	work.mu.Lock()
	sequence := int64(len(work.enrollOrder)) + 1
	enrollment := seam.WorkExecutionEnrollment{SchemaVersion: seam.WorkExecutionSchema, Sequence: sequence, Command: command, Producer: producer.identity, OriginKind: origin.kind, Target: origin.target, RequestDigest: digest, CreatedAt: now}
	work.enrollments[command.WorkOriginID] = workEnrollEntry{key: key, enrollment: enrollment}
	work.enrollOrder = append(work.enrollOrder, command.WorkOriginID)
	work.mu.Unlock()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	s.log.Debug("conversation.work.execution_enrollment_prepared", "module", "conversation", "work_origin_id", command.WorkOriginID, "sequence", sequence, "origin_kind", origin.kind, "conversation_id", origin.target.ConversationID, "config_revision", command.ExpectedConfigRevision)
	return enrollment, nil
}
