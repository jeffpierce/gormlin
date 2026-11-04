package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Canceler interface {
	Cancel(context.Context, seam.OpaqueID) (seam.CancelOutcome, error)
}

type UsageAttemptReader interface {
	AttemptsByID(context.Context, []seam.OpaqueID) ([]seam.UsageAttemptView, error)
}

type UsageOperationAttemptReader interface {
	AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error)
}

type Runtime struct {
	store                    *goals.Store
	cancel                   Canceler
	usage                    UsageAttemptReader
	usageOperations          UsageOperationAttemptReader
	childAttributionReader   seam.GoalChildAttributionSourceReader
	dagRunReader             seam.GoalDAGRunReader
	valuator                 seam.UsageValuator
	operationStateReader     seam.GoalOperationStateReader
	accountingChangeObserver func(context.Context, seam.OpaqueID)
	stopChildren             func(context.Context, seam.OpaqueID, []seam.GoalChildOriginReference) error
	stopEffectsContext       func(context.Context) (context.Context, func())
	kickoff                  func(context.Context, seam.GoalReceipt, seam.GoalCommandContext) error
	runs                     seam.GoalRunLister
}

// SetRunLister connects the Jobs run list shown on goal views.
func (r *Runtime) SetRunLister(lister seam.GoalRunLister) {
	if r != nil {
		r.runs = lister
	}
}

// attachRuns fills each view's Runs from the Jobs store. A failed list leaves
// the runs empty and logs the cause; goal state never depends on it.
func (r *Runtime) attachRuns(ctx context.Context, page *seam.GoalReadReply) {
	for i := range page.Goals {
		page.Goals[i].Runs = []seam.GoalRunRef{}
		if r.runs == nil || page.Goals[i].HistoryOmitted {
			continue
		}
		runs, more, err := r.runs.ListGoalRuns(ctx, page.Goals[i].GoalID, seam.MaxGoalRuns)
		if err != nil {
			slog.Warn("goal runs not listed", "module", "goals", "goal_id", page.Goals[i].GoalID, "cause", err.Error(), "effect", "goal shown without its runs")
			continue
		}
		if runs != nil {
			page.Goals[i].Runs = runs
		}
		page.Goals[i].RunsMore = more
	}
}

func New(store *goals.Store, cancel Canceler) *Runtime { return &Runtime{store: store, cancel: cancel} }
func (r *Runtime) SetCanceler(cancel Canceler) {
	if r != nil {
		r.cancel = cancel
	}
}

func (r *Runtime) SetUsageReader(reader UsageAttemptReader) {
	if r != nil {
		r.usage = reader
		r.usageOperations, _ = reader.(UsageOperationAttemptReader)
	}
}

func (r *Runtime) SetGoalChildAttributionSourceReader(reader seam.GoalChildAttributionSourceReader) {
	if r != nil {
		r.childAttributionReader = reader
	}
}

func (r *Runtime) SetGoalDAGRunReader(reader seam.GoalDAGRunReader) {
	if r != nil {
		r.dagRunReader = reader
		if lister, ok := reader.(seam.GoalRunLister); ok {
			r.runs = lister
		}
	}
}

// SetValuator composes exact immutable price valuation for goal accounting.
func (r *Runtime) SetValuator(valuator seam.UsageValuator) {
	if r != nil {
		r.valuator = valuator
	}
}

func (r *Runtime) SetGoalOperationStateReader(reader seam.GoalOperationStateReader) {
	if r != nil {
		r.operationStateReader = reader
	}
}

// SetAccountingChangeObserver installs a post-commit enqueue hint. The
// observer should coalesce exact goal IDs and return immediately.
func (r *Runtime) SetAccountingChangeObserver(observer func(context.Context, seam.OpaqueID)) {
	if r != nil {
		r.accountingChangeObserver = observer
	}
}

func (r *Runtime) SetChildStopper(stop func(context.Context, seam.OpaqueID, []seam.GoalChildOriginReference) error) {
	if r != nil {
		r.stopChildren = stop
	}
}

// SetStopEffectsContextFactory gives post-commit cancellation effects a
// context that survives cancellation of the operation issuing Stop while
// remaining tied to the owning host lifetime.
func (r *Runtime) SetStopEffectsContextFactory(factory func(context.Context) (context.Context, func())) {
	if r != nil {
		r.stopEffectsContext = factory
	}
}

func (r *Runtime) SetCommandKickoff(kickoff func(context.Context, seam.GoalReceipt, seam.GoalCommandContext) error) {
	if r != nil {
		r.kickoff = kickoff
	}
}

func (r *Runtime) TargetResolver(reader interface {
	ReadContextSuccessor(context.Context, seam.OpaqueID) (seam.ContextRollover, error)
	ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error)
}) seam.GoalTargetResolver {
	return targetResolver{reader: reader}
}

func (r *Runtime) ReadGoal(ctx context.Context, q seam.GoalReadQuery) (seam.GoalReadReply, error) {
	if r == nil || r.store == nil {
		return seam.GoalReadReply{}, fmt.Errorf("goal runtime is unavailable")
	}
	page, err := r.store.ReadGoal(ctx, q)
	if err != nil {
		return seam.GoalReadReply{}, err
	}
	r.attachRuns(ctx, &page)
	if page.Projection == seam.GoalReadCurrent || page.History != nil {
		return page, nil
	}
	for i := range page.Goals {
		at := time.Now().UTC()
		if page.Goals[i].State == seam.GoalCompleted {
			for j := len(page.Goals[i].Receipts) - 1; j >= 0; j-- {
				receipt := page.Goals[i].Receipts[j]
				if receipt.Action == seam.GoalComplete {
					at = receipt.CreatedAt
					break
				}
			}
		}
		page.Goals[i].Accounting = r.accountingView(ctx, page.Goals[i], at)
	}
	return page, nil
}

func (r *Runtime) ApplyGoal(ctx context.Context, command seam.GoalCommand, caller seam.GoalCommandContext) (seam.GoalReceipt, error) {
	if r == nil || r.store == nil {
		return seam.GoalReceipt{}, fmt.Errorf("goal runtime is unavailable")
	}
	var before seam.GoalView
	if command.Action == seam.GoalStop {
		page, err := r.store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: command.GoalID, PrincipalID: caller.PrincipalID, Limit: 1})
		if err != nil {
			return seam.GoalReceipt{}, err
		}
		if len(page.Goals) != 1 {
			return seam.GoalReceipt{}, fmt.Errorf("goal runtime: exact goal is unavailable")
		}
		before = page.Goals[0]
		caller.ActiveOperations = append([]seam.GoalOperationReference(nil), before.OperationRefs...)
		caller.ChildOriginRefs = append([]seam.GoalChildOriginReference(nil), before.ChildOriginRefs...)
	}
	receipt, err := r.store.ApplyGoal(ctx, command, caller)
	if err != nil {
		return receipt, err
	}
	if command.Action == seam.GoalComplete {
		_, snapshotErr := r.RecordCompletionAccounting(ctx, caller.PrincipalID, receipt.GoalID, receipt.ReceiptID, false)
		err = errors.Join(err, snapshotErr)
		r.notifyAccountingChange(ctx, receipt.GoalID)
	}
	if command.Action == seam.GoalStop {
		effectsCtx, releaseEffects := r.stopEffectsContextFor(ctx)
		defer releaseEffects()
		for _, ref := range receipt.OperationRefs {
			if ref.OperationID == "" || ref.Role == "delegated" {
				continue
			}
			observation := seam.GoalCancellationObservation{GoalID: receipt.GoalID, OperationID: ref.OperationID, ObservedAt: time.Now().UTC()}
			var state seam.GoalOperationState
			var stateErr error
			if r.operationStateReader != nil {
				state, stateErr = r.operationStateReader.ReadGoalOperationState(effectsCtx, caller.PrincipalID, ref.OperationID)
			}
			if stateErr == nil && state.Known && state.Terminal {
				observation.State, observation.Cause = "already_terminal", state.State
				if recordErr := r.store.RecordGoalCancellation(effectsCtx, observation); recordErr != nil {
					err = errors.Join(err, recordErr)
				}
				continue
			}
			if r.cancel == nil {
				observation.State, observation.Cause = "unavailable", "message cancellation authority is not composed"
			} else {
				outcome, cancelErr := r.cancel.Cancel(effectsCtx, ref.OperationID)
				observation.State = string(outcome)
				if cancelErr != nil {
					observation.Cause = cancelErr.Error()
				}
			}
			if recordErr := r.store.RecordGoalCancellation(effectsCtx, observation); recordErr != nil {
				err = errors.Join(err, recordErr)
			}
		}
		if r.stopChildren != nil && len(receipt.ChildOriginRefs) > 0 {
			if stopErr := r.stopChildren(effectsCtx, receipt.GoalID, r.conversationChildRefs(effectsCtx, receipt.GoalID, receipt.ChildOriginRefs)); stopErr != nil {
				err = errors.Join(err, stopErr)
			}
		}
	}
	if r.kickoff != nil && !caller.DeferKickoff && (receipt.Action == seam.GoalCreate || receipt.Action == seam.GoalResume) && receipt.State == seam.GoalActive {
		if kickoffErr := r.kickoff(ctx, receipt, caller); kickoffErr != nil {
			recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			recordErr := r.store.RecordCommandContinuationFailure(recordCtx, receipt, kickoffErr.Error())
			cancel()
			err = errors.Join(err, kickoffErr, recordErr)
		}
	}
	return receipt, err
}

func (r *Runtime) stopEffectsContextFor(source context.Context) (context.Context, func()) {
	if r != nil && r.stopEffectsContext != nil {
		ctx, release := r.stopEffectsContext(source)
		if ctx != nil {
			if release == nil {
				release = func() {}
			}
			return ctx, release
		}
		if release != nil {
			release()
		}
	}
	return source, func() {}
}

func (r *Runtime) EvaluateGoalBoundary(ctx context.Context, obs seam.GoalContinuationObservation) (seam.GoalContinuationDecision, error) {
	return r.store.EvaluateGoalBoundary(ctx, obs)
}
func (r *Runtime) BindGoalContinuationInbox(ctx context.Context, b seam.GoalContinuationInboxBinding) error {
	return r.store.BindGoalContinuationInbox(ctx, b)
}
func (r *Runtime) GoalForContinuationInboxItem(ctx context.Context, id seam.OpaqueID) (seam.GoalInboxAttribution, bool, error) {
	return r.store.GoalForContinuationInboxItem(ctx, id)
}
func (r *Runtime) ListPendingGoalContinuationInboxes(ctx context.Context, p, a seam.OpaqueID, limit int) ([]seam.GoalContinuationInboxBinding, error) {
	return r.store.ListPendingGoalContinuationInboxes(ctx, p, a, limit)
}
func (r *Runtime) RecordGoalContinuationAdmission(ctx context.Context, a seam.GoalContinuationAdmission) error {
	return r.store.RecordGoalContinuationAdmission(ctx, a)
}
func (r *Runtime) GoalControlEventsForInboxItems(ctx context.Context, ids []seam.OpaqueID) ([]seam.GoalControlEvent, error) {
	return r.store.GoalControlEventsForInboxItems(ctx, ids)
}
func (r *Runtime) GoalControlEventsForOperation(ctx context.Context, id seam.OpaqueID) ([]seam.GoalControlEvent, error) {
	return r.store.GoalControlEventsForOperation(ctx, id)
}
func (r *Runtime) GoalControlEventsForOperations(ctx context.Context, ids []seam.OpaqueID) (map[seam.OpaqueID][]seam.GoalControlEvent, error) {
	return r.store.GoalControlEventsForOperations(ctx, ids)
}
func (r *Runtime) CaptureGoalExecution(ctx context.Context, c seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	return r.store.CaptureGoalExecution(ctx, c)
}
func (r *Runtime) GoalExecutionForOperation(ctx context.Context, id seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return r.store.GoalExecutionForOperation(ctx, id)
}
func (r *Runtime) AttributeUsageAttempt(ctx context.Context, goal seam.OpaqueID, rev uint64, attempt seam.OpaqueID, role string) error {
	return r.store.AttributeUsageAttempt(ctx, goal, rev, attempt, role)
}
func (r *Runtime) LinkGoalChildOrigin(ctx context.Context, goal seam.OpaqueID, rev uint64, origin seam.OpaqueID) error {
	return r.store.LinkGoalChildOrigin(ctx, goal, rev, origin)
}
func (r *Runtime) RecordGoalChildOriginOutcome(ctx context.Context, goal, origin seam.OpaqueID, state string, at time.Time) error {
	if err := r.store.RecordGoalChildOriginOutcome(ctx, goal, origin, state, at); err != nil {
		return err
	}
	r.notifyAccountingChange(ctx, goal)
	return nil
}
func (r *Runtime) RecordGoalCancellation(ctx context.Context, o seam.GoalCancellationObservation) error {
	return r.store.RecordGoalCancellation(ctx, o)
}
func (r *Runtime) LinkGoalChildOriginToParentOperation(ctx context.Context, parent, origin seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	return r.store.LinkGoalChildOriginToParentOperation(ctx, parent, origin)
}

var _ seam.GoalAuthority = (*Runtime)(nil)
var _ seam.GoalExecutionSnapshotAuthority = (*Runtime)(nil)
var _ seam.GoalContinuationAuthority = (*Runtime)(nil)
var _ seam.GoalControlEventAuthority = (*Runtime)(nil)
var _ seam.GoalUsageMembershipWriter = (*Runtime)(nil)
