package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// preparedWorkExecution freezes callback qualification before the caller
// takes its short final activation fence. Enrollment itself is process-local.
type preparedWorkExecution struct {
	command  seam.WorkExecutionEnroll
	origin   dispatchOrigin
	producer *WorkProducer
	children *childState
	existing *seam.WorkExecutionEnrollment
}

func (s *Store) enrollWorkExecution(ctx context.Context, producer *WorkProducer, command seam.WorkExecutionEnroll) (seam.WorkExecutionEnrollment, error) {
	prepared, err := s.prepareWorkExecution(ctx, producer, command)
	if err != nil {
		return seam.WorkExecutionEnrollment{}, err
	}
	return s.publishPreparedWorkExecution(ctx, prepared)
}

// Callback/config qualification happens outside caller-owned activation fences.
func (s *Store) prepareWorkExecution(ctx context.Context, producer *WorkProducer, command seam.WorkExecutionEnroll) (preparedWorkExecution, error) {
	var out preparedWorkExecution
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return out, err
	}
	body, err := canonicalExecutionEnroll(command)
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
	origin, err := (&WorkDispatch{store: s, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: command.WorkOriginID}}).loadOrigin(ctx)
	if err != nil {
		return out, err
	}
	work.mu.Lock()
	existing, exists := work.enrollments[command.WorkOriginID]
	work.mu.Unlock()
	if exists {
		previous := existing.enrollment
		if previous.Producer != producer.identity {
			return out, admissionProtocol("work_origin_producer_mismatch", "The work origin belongs to a different producer.")
		}
		return preparedWorkExecution{existing: &previous}, nil
	}
	if origin.kind != "child" {
		return out, admissionProtocol("wake_uses_inbox", "Wake input does not enroll in the work executor.")
	}
	if origin.kind == "child" && command.ParentBinding == nil && command.ParentRouteModel == nil {
		return out, admissionProtocol("execution_parent_binding", "Child execution requires an explicit parent result binding.")
	}
	if origin.kind == "child" && command.ParentBinding != nil && command.ParentRouteModel != nil {
		return out, admissionProtocol("execution_parent_selection", "Child execution cannot have two parent result selections.")
	}

	if err = producer.validator(ctx, producer.identity, command.ProducerRevision); err != nil {
		return out, err
	}
	if err = s.validateWorkSelection(ctx, command.ExpectedConfigRevision, origin.binding, origin.routeModel); err != nil {
		return out, err
	}
	if command.ParentBinding != nil {
		if err = s.validateWorkSelection(ctx, command.ExpectedConfigRevision, *command.ParentBinding, nil); err != nil {
			return out, err
		}
	}
	if command.ParentRouteModel != nil {
		if err = s.validateWorkSelection(ctx, command.ExpectedConfigRevision, seam.WorkBindingIntent{}, command.ParentRouteModel); err != nil {
			return out, err
		}
	}
	children, err := s.children()
	if err != nil {
		return out, err
	}
	return preparedWorkExecution{command: command, origin: origin, producer: producer, children: children}, nil
}

// The activation fence calls only this final publication, never validators or
// config callbacks. Once visible, enrollment is returned even if cancellation
// follows immediately; the runtime owns the observed cancellation outcome.
func (s *Store) publishPreparedWorkExecution(ctx context.Context, prepared preparedWorkExecution) (seam.WorkExecutionEnrollment, error) {
	if prepared.existing != nil {
		return *prepared.existing, nil
	}
	command, origin, producer := prepared.command, prepared.origin, prepared.producer
	var out seam.WorkExecutionEnrollment
	var err error
	now := time.Now().UTC()
	b := workAdmissionBoundaryFor(command.WorkOriginID)
	b.mu.Lock()
	work.mu.Lock()
	if existing, exists := work.enrollments[command.WorkOriginID]; exists {
		work.mu.Unlock()
		b.mu.Unlock()
		if existing.enrollment.Producer != producer.identity {
			return out, admissionProtocol("work_origin_producer_mismatch", "The work origin belongs to a different producer.")
		}
		return existing.enrollment, nil
	}
	work.mu.Unlock()
	prepared.children.mu.Lock()
	_, stopped := prepared.children.stops[command.WorkOriginID]
	prepared.children.mu.Unlock()
	if stopped {
		b.mu.Unlock()
		return out, childStopRefusal()
	}
	work.mu.Lock()
	if _, stopped = work.stops[command.WorkOriginID]; stopped {
		work.mu.Unlock()
		b.mu.Unlock()
		return out, workOriginStopRefusal()
	}
	if err = ctx.Err(); err == nil {
		err = producer.validFor(s)
	}
	if err != nil {
		work.mu.Unlock()
		b.mu.Unlock()
		return out, err
	}
	sequence := int64(len(work.enrollOrder)) + 1
	enrollment := seam.WorkExecutionEnrollment{SchemaVersion: seam.WorkExecutionSchema, Sequence: sequence, Command: command, Producer: producer.identity, OriginKind: origin.kind, Target: origin.target, CreatedAt: now}
	work.enrollments[command.WorkOriginID] = workEnrollEntry{enrollment: enrollment}
	work.enrollOrder = append(work.enrollOrder, command.WorkOriginID)
	work.mu.Unlock()
	b.mu.Unlock()
	// Enrollment is now visible. Later cancellation cannot turn this into a
	// definitely-not-enrolled error; the executor owns truthful cancellation.
	finishAfterStateNotifications(ctx, func() {
		signalWork(WorkChangeEnrollment)
		s.log.Debug("conversation.work.execution_enrollment_prepared", "module", "conversation", "work_origin_id", command.WorkOriginID, "sequence", sequence, "origin_kind", origin.kind, "conversation_id", origin.target.ConversationID, "config_revision", command.ExpectedConfigRevision)
	})
	return enrollment, nil
}
