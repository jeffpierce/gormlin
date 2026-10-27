package dag

import (
	"context"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// holdSnapshot projects one hold of run r onto the wire snapshot.
func (s *Store) holdSnapshot(r *runDoc, h *holdDoc) seam.DAGHoldSnapshot {
	snap := seam.DAGHoldSnapshot{HoldID: h.ID, Sequence: h.Sequence, Generation: h.Generation, RunID: r.RunID, TaskID: h.TaskID, AttemptID: h.AttemptID,
		WorkOriginID: h.OriginID, OperationID: seam.OpaqueID(h.Operation), ToolCallID: h.ToolCallID, Child: h.Child, State: h.State,
		Question: h.Question, Evidence: h.Evidence, Proposal: h.Proposal, CreatedAt: parseTime(h.CreatedAt), UpdatedAt: parseTime(h.UpdatedAt)}
	task := r.task(h.TaskID)
	var attemptState string
	var current seam.OpaqueID
	if task != nil {
		snap.Order = task.Spec.Instructions
		current = task.Current
		if a := r.currentAttempt(task); a != nil {
			attemptState = a.State
		}
	}
	if h.Ruling != nil {
		rl := &seam.DAGHoldRuling{RulingID: h.Ruling.ID, ReceiptID: h.Ruling.ReceiptID, CommandID: h.Ruling.CommandID, Action: h.Ruling.Action,
			Reply: h.Ruling.Reply, ProposalID: h.Ruling.ProposalID, CreatedAt: parseTime(h.Ruling.CreatedAt)}
		if h.Ruling.ReceivedAt != "" {
			v := parseTime(h.Ruling.ReceivedAt)
			rl.ReceivedAt = &v
		}
		snap.Ruling = rl
	}
	snap.WorkerAvailable = workerWaiting(s, snap.OperationID, h.ToolCallID)
	live := snap.AttemptID == current && !terminalAttempt(attemptState)
	snap.CanReply = h.State == holdOpen && live && snap.WorkerAvailable
	snap.CanApprove = snap.CanReply && snap.Proposal != nil
	snap.CanCancel = (h.State == holdOpen || h.State == holdRuled) && live
	if !snap.WorkerAvailable && (h.State == holdOpen || h.State == holdRuled) {
		snap.UnavailableReason = "worker_not_available"
	}
	if snap.Proposal != nil && !snap.CanApprove {
		snap.ApprovalUnavailableReason = "worker_not_available"
	}
	return snap
}

// holdPage lists holds of a principal in ascending sequence. It is called
// under the registry mutex from a readAll callback.
func (s *Store) holdPage(all []*runDoc, principal string, runID seam.OpaqueID, after int64, limit int, settled bool) ([]seam.DAGHoldSnapshot, bool, int64) {
	var rows []seam.DAGHoldSnapshot
	for _, r := range all {
		if r.Principal != principal || (runID != "" && r.RunID != runID) {
			continue
		}
		for _, h := range r.Holds {
			if h.Sequence <= after || (!settled && h.State != holdOpen && h.State != holdRuled && h.State != holdCancel) {
				continue
			}
			rows = append(rows, s.holdSnapshot(r, h))
		}
	}
	sortHolds(rows)
	out := []seam.DAGHoldSnapshot{}
	var next int64
	for _, h := range rows {
		if len(out) == limit {
			return out, true, next
		}
		out = append(out, h)
		next = h.Sequence
	}
	return out, false, next
}

func sortHolds(rows []seam.DAGHoldSnapshot) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && rows[j].Sequence < rows[j-1].Sequence; j-- {
			rows[j], rows[j-1] = rows[j-1], rows[j]
		}
	}
}

// readHold returns one hold by id from whichever run owns it.
func (s *Store) readHold(id seam.OpaqueID) (seam.DAGHoldSnapshot, error) {
	var out seam.DAGHoldSnapshot
	found := false
	err := s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if h := r.hold(id); h != nil {
				out, found = s.holdSnapshot(r, h), true
			}
		}
		return nil
	})
	if err == nil && !found {
		err = invalid("hold_missing", "The worker hold is unavailable.")
	}
	return out, err
}

func (s *Store) ReadWorkerHold(_ context.Context, id seam.DAGWorkerIdentity, holdID seam.OpaqueID) (seam.DAGHoldSnapshot, error) {
	if !validHoldID(holdID) || id.OperationID == "" || id.ToolCallID == "" {
		return seam.DAGHoldSnapshot{}, invalid("hold_identity", "The worker hold identity is incomplete.")
	}
	var owned bool
	err := s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if h := r.hold(holdID); h != nil {
				owned = holdActorMatches(h, id)
			}
		}
		return nil
	})
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	snap, err := s.readHold(holdID)
	if err != nil {
		return snap, err
	}
	if !owned || snap.OperationID != id.OperationID || snap.ToolCallID != id.ToolCallID {
		return seam.DAGHoldSnapshot{}, invalid("hold_actor", "The worker identity does not own this hold.")
	}
	return snap, nil
}

// holdActorMatches reports whether id is the worker that opened h.
func holdActorMatches(h *holdDoc, id seam.DAGWorkerIdentity) bool {
	w := id.Origin.Work
	return w != nil && h.Operation == string(id.OperationID) && h.ToolCallID == id.ToolCallID && h.Standing == string(id.StandingAgentID) &&
		h.OriginID == w.WorkOriginID && h.Config != 0 && strconv.FormatUint(h.Config, 10) == id.ConfigRevision.String()
}

func receivedTime(v string) (t time.Time) { t, _ = time.Parse(time.RFC3339Nano, v); return }
