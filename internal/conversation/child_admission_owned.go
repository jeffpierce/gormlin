package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildAdmissionOwner joins an external job's retained identity to child
// enrollment. Retain must persist before returning. Activate must fence Stop
// for the duration of publish. Neither callback may manufacture a new child.
type ChildAdmissionOwner struct {
	Retain    func(seam.ChildAdmission) error
	Workspace *seam.AcceptedWorkspace
	Activate  func(publish func() error) error
	// AgentFailureSelection is optional process-local evidence for the exact
	// prepared-agent refusal selected by this admission, not an effect receipt.
	AgentFailureSelection *PreparedAgentFailureSelection
}

func (s *Store) AdmitOwnedSelectionPreparedChild(ctx context.Context, producer *WorkProducer, prepared PreparedChildAdmission, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate, owner ChildAdmissionOwner) (seam.ChildAdmission, error) {
	if owner.Retain == nil || owner.Activate == nil || (parentBinding == nil) == (parentRouteModel == nil) {
		return seam.ChildAdmission{}, admissionProtocol("child_owner", "Child admission requires retention, activation and one parent selection.")
	}
	prepared.inner.owner = &owner
	return s.admitChildPrepared(ctx, producer, prepared.inner, parentBinding, parentRouteModel)
}

func (s *Store) finishOwnedChild(ctx context.Context, producer *WorkProducer, cmd seam.ChildCreateCommand, child seam.ChildAdmission, owner ChildAdmissionOwner, binding *seam.WorkBindingIntent, route *seam.RouteModelCoordinate) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	// The owner records the exact child and command before any executable effect.
	// Even failure writing the child job can then recover this same identity.
	started := time.Now()
	err := owner.Retain(child)
	s.noteChildPersistence(ctx, child, "owner_retain", time.Since(started), childPersistenceCause(err))
	if err != nil {
		return err
	}
	command := seam.WorkExecutionEnroll{WorkOriginID: child.WorkOriginID, ProducerRevision: cmd.ProducerRevision, ExpectedConfigRevision: cmd.ExpectedConfigRevision, ParentBinding: binding, ParentRouteModel: route}
	if _, err := s.restoreRetainedChildOrigin(ctx, producer, cmd, child, &command); err != nil {
		return err
	}
	if owner.Workspace != nil {
		if err := s.InheritChildWorkspace(ctx, producer, child.WorkOriginID, *owner.Workspace); err != nil {
			return err
		}
	}
	// Delivery was saved with the initial assignment, before any cancellation
	// could capture results. Never rewrite that assignment from a stale copy.
	// Producer and selection callbacks run before the owner's activation
	// fence; the final publish still rechecks cancellation and owner lifetime.
	prepared, err := s.prepareWorkExecution(ctx, producer, command)
	if err != nil {
		return err
	}
	return owner.Activate(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := s.publishPreparedWorkExecution(ctx, prepared)
		return err
	})
}

// RestoreRetainedChildOrigin repairs only the assignment part of an interrupted
// join. It never enrolls or invokes work. The caller cancels this exact origin.
// Existing results and delivery records must never be overwritten by recovery.
// The effect says whether it wrote the assignment, also when it then failed.
func (s *Store) RestoreRetainedChildOrigin(ctx context.Context, producer *WorkProducer, input seam.ChildCreateCommand, child seam.ChildAdmission) (seam.EffectState, error) {
	return s.restoreRetainedChildOrigin(ctx, producer, input, child, nil)
}

func (s *Store) restoreRetainedChildOrigin(ctx context.Context, producer *WorkProducer, input seam.ChildCreateCommand, child seam.ChildAdmission, delivery *seam.WorkExecutionEnroll) (wrote seam.EffectState, err error) {
	wrote = seam.EffectNone
	started := time.Now()
	var qualifiedAt time.Time
	defer func() {
		if err != nil && qualifiedAt.IsZero() {
			s.noteChildPersistence(ctx, child, "assignment_qualification", time.Since(started), childPersistenceCause(err))
		}
	}()
	if err := producer.validFor(s); err != nil {
		return wrote, err
	}
	if err := producer.validator(ctx, producer.identity, child.ProducerRevision); err != nil {
		return wrote, err
	}
	cmd, body, err := canonicalizeChildCommand(input)
	if err != nil {
		return wrote, err
	}
	// The retained admission and the command came from the same admission, so
	// their copies of the producer, command id, revision and upstream are not
	// compared. The origin and child conversation must name the job and the
	// creation owner; the command's parent is still checked against the live
	// producer, the target the assignment is delivered to.
	if child.WorkOriginID == "" || child.Child.ConversationID == "" ||
		cmd.Source != cmd.Destination || !childParentMatches(producer.identity, cmd.Source) {
		return wrote, admissionProtocol("retained_child_identity", "The retained child has no work origin or the command names a different parent.")
	}
	var accepted canonicalChildCommand
	if err := json.Unmarshal(body, &accepted); err != nil {
		return wrote, err
	}
	qualifiedAt = time.Now()
	if wrote, err = s.restoreChildAssignment(ctx, childOriginRecord{Admission: child, Command: accepted, Delivery: delivery}); err != nil {
		return wrote, err
	}
	s.completeRecoveredChildCreation(ctx, child, qualifiedAt.Sub(started))
	return wrote, nil
}
