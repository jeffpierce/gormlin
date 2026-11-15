package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// childQuietResult is the record of a child result that woke no one: the
// child ended a turn with no text while its own work was still running. The
// result itself stays in the child's results; this record is its disposition,
// kept in the child's job file beside the publications.
type childQuietResult struct {
	ChildWorkOriginID seam.OpaqueID    `json:"child_work_origin_id"`
	ResultID          seam.OpaqueID    `json:"result_id"`
	ReceiptID         seam.OpaqueID    `json:"receipt_id"`
	Reason            string           `json:"reason"`
	Outstanding       childOutstanding `json:"outstanding"`
	// FoldedInto is the result whose parent wake carried this one's count.
	FoldedInto  seam.OpaqueID `json:"folded_into,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	HookPending bool          `json:"hook_pending,omitempty"`
}

// recordQuietChildResult keeps the no-wake disposition of a result. The hook
// (goal accounting) still runs, exactly as it would after a wake.
func (s *Store) recordQuietChildResult(ctx context.Context, st *childState, producer *WorkProducer, cmd seam.ChildResultPublishCommand, obs seam.ChildResultObservation, decision childWakeDecision, hook func(context.Context, seam.ChildResultDisposition) error) (seam.ChildResultPublication, error) {
	rec := childQuietResult{ChildWorkOriginID: obs.ChildWorkOriginID, ResultID: obs.ResultID, ReceiptID: seam.NewOpaqueID(),
		Reason: decision.Reason, Outstanding: decision.Outstanding, CreatedAt: time.Now().UTC(), HookPending: hook != nil}
	if err := holdQuietPublication(st, s.homes.Jobs, producer.identity, cmd, obs, rec); err != nil {
		return seam.ChildResultPublication{}, err
	}
	releaseRoot, err := s.homes.Jobs.RetainAuthority()
	if err != nil {
		if cleanup := detachQuietPublication(st, obs.ResultID); cleanup != nil {
			finishAfterStateNotifications(ctx, cleanup)
		}
		return seam.ChildResultPublication{}, err
	}
	pin, err := s.homes.Jobs.BeginFinalization(string(obs.ChildWorkOriginID))
	if err != nil {
		releaseRoot()
		if cleanup := detachQuietPublication(st, obs.ResultID); cleanup != nil {
			finishAfterStateNotifications(ctx, cleanup)
		}
		return seam.ChildResultPublication{}, err
	}
	if err = attachQuietAuthority(st, obs.ResultID, pin, releaseRoot); err != nil {
		finishAfterStateNotifications(ctx, func() { pin.Close(); releaseRoot() })
		if cleanup := detachQuietPublication(st, obs.ResultID); cleanup != nil {
			finishAfterStateNotifications(ctx, cleanup)
		}
		return seam.ChildResultPublication{}, err
	}
	if err := s.reconcileQuietUnlocked(ctx, st, producer, cmd, obs); err != nil {
		s.log.Error("conversation.child.quiet_record_failed", "module", "conversation", "result_id", obs.ResultID,
			"child_origin_id", obs.ChildWorkOriginID, "cause", err.Error(), "effect", "the result is retried on the next pass")
		return seam.ChildResultPublication{}, err
	}
	if err := s.finishQuietChildHook(ctx, st, rec, hook); err != nil {
		return seam.ChildResultPublication{}, err
	}
	o := decision.Outstanding
	s.log.Info("conversation.child.wake_suppressed", "module", "conversation", "receipt", true, "result_id", obs.ResultID,
		"receipt_id", rec.ReceiptID, "child_origin_id", obs.ChildWorkOriginID, "child_conversation_id", obs.Child.ConversationID,
		"parent_conversation_id", obs.Parent.ConversationID, "source_kind", obs.Source.Kind, "source_operation_id", obs.Source.OperationID,
		"outcome", obs.Outcome, "final_text", "absent", "reason", rec.Reason, "outstanding", o.total(),
		"outstanding_children", o.Children, "outstanding_quiet_children", o.QuietChildren, "outstanding_jobs", o.Jobs,
		"queued_inbox", o.QueuedInbox, "later_turns", o.LaterTurns,
		"effect", "kept in the child's results without waking the parent; the parent's next wake from this child carries the count")
	return quietPublication(obs, rec), nil
}

// quietPublication answers the producer for a result recorded without a wake.
// It has no wake and no parent frame.
func quietPublication(obs seam.ChildResultObservation, rec childQuietResult) seam.ChildResultPublication {
	return seam.ChildResultPublication{SchemaVersion: seam.ChildResultPublicationSchema, ReceiptID: rec.ReceiptID,
		ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, CreatedAt: rec.CreatedAt}
}

// pendingQuietFold collects the quiet results of a child origin that no wake
// has carried yet.
func (st *childState) pendingQuietFold(origin seam.OpaqueID) (*seam.ChildQuietFold, []seam.OpaqueID) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var ids []seam.OpaqueID
	var last childQuietResult
	for id, q := range st.quiet {
		if q.ChildWorkOriginID != origin || q.FoldedInto != "" {
			continue
		}
		ids = append(ids, id)
		if q.CreatedAt.After(last.CreatedAt) {
			last = q
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	note := fmt.Sprintf("%d earlier turn(s) of this child ended with no text while its own subagents or jobs were still running; they were recorded without waking you.", len(ids))
	return &seam.ChildQuietFold{Count: len(ids), LastResultID: last.ResultID, Note: note}, ids
}

// markQuietFolded records which wake carried the quiet results' count, so a
// later wake counts only the quiet turns after it.
func (s *Store) markQuietFolded(ctx context.Context, st *childState, origin, into seam.OpaqueID, ids []seam.OpaqueID) {
	folded := make(map[seam.OpaqueID]bool, len(ids))
	st.mu.Lock()
	for _, id := range ids {
		folded[id] = true
		if q, ok := st.quiet[id]; ok {
			q.FoldedInto = into
			st.quiet[id] = q
		}
	}
	st.mu.Unlock()
	err := s.updateChildJobBodyContext(ctx, origin, func(r *childOriginRecord) {
		for i := range r.Quiet {
			if folded[r.Quiet[i].ResultID] {
				r.Quiet[i].FoldedInto = into
			}
		}
	})
	if err != nil {
		s.log.Error("conversation.child.quiet_fold_record_failed", "module", "conversation", "child_origin_id", origin, "result_id", into,
			"cause", err.Error(), "effect", "after a restart this child's next wake counts these quiet turns again")
	}
}

// adoptQuietRecords moves the quiet dispositions stored in a job body into
// the in-process book. st.mu is held.
func (st *childState) adoptQuietRecords(rec *childOriginRecord) int {
	for _, q := range rec.Quiet {
		st.quiet[q.ResultID] = q
	}
	n := len(rec.Quiet)
	rec.Quiet = nil
	return n
}

// disposition words a quiet record for a publication hook.
func (q childQuietResult) disposition() seam.ChildResultDisposition {
	o := q.Outstanding
	return seam.ChildResultDisposition{Quiet: true, Reason: q.Reason, Outstanding: o.total(), Children: o.Children + o.QuietChildren, Jobs: o.Jobs}
}

// The quiet disposition and its accounting hook settle separately. A saved
// no-wake result cannot hide a failed hook from the next source scan.
func (s *Store) finishQuietChildHook(ctx context.Context, st *childState, rec childQuietResult, hook func(context.Context, seam.ChildResultDisposition) error) error {
	if !rec.HookPending {
		return nil
	}
	if hook == nil {
		return admissionProtocol("child_quiet_accounting_pending", "The retained quiet result still requires its owner accounting hook before settlement.")
	}
	if hook != nil {
		if err := runChildPublicationHook(ctx, st, hook, rec.disposition()); err != nil {
			return err
		}
	}
	if err := s.updateChildJobBodyContext(ctx, rec.ChildWorkOriginID, func(r *childOriginRecord) {
		for i := range r.Quiet {
			if r.Quiet[i].ResultID == rec.ResultID {
				r.Quiet[i].HookPending = false
			}
		}
	}); err != nil {
		return err
	}
	st.mu.Lock()
	current := st.quiet[rec.ResultID]
	current.HookPending = false
	st.quiet[rec.ResultID] = current
	st.mu.Unlock()
	return nil
}
