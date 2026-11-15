// executor_reconcile.go owns one reconcile pass of the enrolled-work executor: reading the enrollments,
// parking one whose parent is gone, and reconciling each (moved out of executor.go, which keeps the
// Executor type, its construction and its loop).

package workexecution

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (e *Executor) reconcile(ctx context.Context) (err error) {
	e.deliverRestartedChildren(ctx)
	// Every producer shares the conversation inbox. Wake origins retain source
	// provenance; this executor never turns them into separate provider calls.
	defer func() {
		if resumeErr := e.messages.ResumePendingInbox(ctx, e.endpoint); resumeErr != nil {
			err = errors.Join(err, at("resume_pending_inbox", resumeErr))
		}
	}()
	e.mu.Lock()
	after := e.cursor
	e.mu.Unlock()
	page, err := e.store.ListWorkExecutions(ctx, after, pageSize)
	if err != nil {
		return at("list_enrolled_work", err)
	}
	if !page.HasMore {
		e.mu.Lock()
		e.cursor = 0
		e.mu.Unlock()
	} else {
		e.mu.Lock()
		e.cursor = page.ThroughSequence
		e.mu.Unlock()
	}
	snapshot, err := e.readConfig(ctx)
	if err != nil {
		return at("read_live_config", err)
	}
	if err := e.reconcileJobResults(ctx, snapshot.Revision); err != nil {
		e.notes.Fail(e.log, slog.LevelWarn, "job_results", boundedError(err), "job result reconciliation held", "effect", "job results not delivered this pass", "cause", boundedError(err))
	}
	sends := 0
	for _, enrollment := range page.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.delayed(enrollment.Command.WorkOriginID) {
			continue
		}
		n, err := e.reconcileOne(ctx, enrollment, snapshot.Revision, sends < maxSendsPerTick)
		if err != nil {
			if e.parkMissingParent(ctx, enrollment, err) {
				continue
			}
			e.hold(enrollment.Command.WorkOriginID, err)
			e.log.Warn("enrollment held", "work_origin_id", safeID(enrollment.Command.WorkOriginID), "cause", boundedError(err), "effect", "enrolled work not advanced; retried with backoff")
			continue
		}
		if n {
			sends++
		}
		e.clearHold(enrollment.Command.WorkOriginID)
		e.mu.Lock()
		delete(e.parked, string(enrollment.Command.WorkOriginID))
		e.mu.Unlock()
	}
	return nil
}

// parkMissingParent settles enrolled work whose parent conversation cannot be read in the active
// folder (archived, or deleted) instead of holding it with a WARN every retry. The work waits quietly
// (one receipt per origin, a one-minute recheck) and resumes by itself if the conversation comes back.
func (e *Executor) parkMissingParent(ctx context.Context, enrollment seam.WorkExecutionEnrollment, err error) bool {
	if stage := errorStage(err); !conversationMissing(err) || (stage != "read_parent_coordinate" && stage != "open_producer") {
		return false
	}
	origin := enrollment.Command.WorkOriginID
	e.hold(origin, err)
	waiting := e.store.ChildOriginWaiting(origin)
	if waiting == 0 {
		// Everything this child had to deliver reached its parent before the conversation left the active
		// folder: nothing is owed, so nothing is logged.
		return true
	}
	e.mu.Lock()
	_, seen := e.parked[string(origin)]
	if !seen {
		if e.parked == nil || len(e.parked) >= maxCacheEntries {
			e.parked = make(map[string]struct{})
		}
		e.parked[string(origin)] = struct{}{}
	}
	e.mu.Unlock()
	if !seen {
		state := "gone"
		if _, historicalErr := e.store.ReadHistoricalConversationCoordinate(ctx, enrollment.Producer.ConversationID); historicalErr == nil {
			state = "archived"
		}
		e.log.Info("enrolled work parked: its parent conversation is not active", "receipt", true, "work_origin_id", safeID(origin),
			"parent_conversation_id", safeID(enrollment.Producer.ConversationID), "parent_state", state, "waiting", waiting,
			"cause", boundedError(err),
			"effect", "nothing is delivered to it; rechecked with bounded backoff up to one minute and resumes if the conversation is active again")
	}
	return true
}

func (e *Executor) reconcileOne(ctx context.Context, enrollment seam.WorkExecutionEnrollment, liveRevision uint64, allowSend bool) (bool, error) {
	if enrollment.OriginKind != "child" {
		return false, nil
	}
	var producer *conversation.WorkProducer
	var err error
	if e.openProducer != nil {
		producer, err = e.openProducer(ctx, e.ctx, enrollment.Producer)
	} else if enrollment.Producer.Kind == conversation.MessageWorkProducerKind {
		producer, _, _, err = e.store.OpenMessageWorkProducer(ctx, e.ctx, enrollment.Producer.ResourceID)
	} else {
		return false, protocol("producer_kind_unknown")
	}
	if err != nil {
		return false, at("open_producer", err)
	}
	if producer == nil {
		return false, protocol("producer_factory_empty")
	}
	snapshot, err := e.store.ReadWorkExecution(ctx, producer, enrollment.Command.WorkOriginID)
	if err != nil {
		var pending *seam.WorkAdmissionUnsettledError
		if errors.As(err, &pending) {
			return e.reconcilePendingAdmission(ctx, producer, enrollment.Command.WorkOriginID, allowSend)
		}
		return false, at("read_execution", err)
	}
	successorReady := snapshot.Invocation != nil && snapshot.RolloverCommandID != "" && snapshot.CurrentTarget.ConversationID != snapshot.Invocation.Command.Target.ConversationID
	if err := e.captureAndPublish(ctx, producer, enrollment, liveRevision); err != nil {
		return false, err
	}
	if snapshot.RolloverPending {
		return false, nil
	}
	if snapshot.Stop != nil || snapshot.OperatorStop != nil || (snapshot.Invocation != nil && !successorReady) || !allowSend {
		return false, nil
	}
	plan, err := e.plan(ctx, producer, enrollment, snapshot, liveRevision)
	if err != nil {
		return false, err
	}
	if plan == nil {
		return false, nil
	}
	admission, err := e.store.NewWorkDispatch(producer, e.endpoint, *plan)
	if err != nil {
		return false, at("build_work_dispatch", err)
	}
	result, err := e.messages.SendWork(ctx, admission, discardSink{})
	if err != nil {
		return false, at("send_work", err)
	}
	e.log.Info("work send observed", "receipt", true, "work_origin_id", safeID(enrollment.Command.WorkOriginID), "command_id", safeID(plan.CommandID), "conversation_id", safeID(plan.Target.ConversationID), "config_revision", plan.ExpectedConfigRevision, "accepted_state", result.Accepted.State)
	return true, nil
}
