package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// holdWake is one notice a run owes its parent. It is saved in the same run
// write as what it tells, and stays there for as long as that is true
// (noticeTrue). Until Admitted is set the parent has not been told: the run
// write tries at once, and every pass of the run tries again. So a refused
// notice survives a restart, and a notice whose cause is gone is dropped.
type holdWake struct {
	Meta     seam.InboxDAGHold     `json:"meta"`
	Question string                `json:"question,omitempty"`
	Evidence string                `json:"evidence,omitempty"`
	Proposal *seam.DAGHoldProposal `json:"proposal,omitempty"`
	Review   bool                  `json:"review,omitempty"`
	// Text is the whole notice of the kinds that are no question.
	Text     string `json:"text,omitempty"`
	Admitted bool   `json:"admitted,omitempty"`
	// Lost counts the times Main moved away before the notice was read. Each
	// time the notice is owed again, as a new inbox item.
	Lost int `json:"lost,omitempty"`
}

// meta is the notice's identity. A review hold is recorded without its kind
// and attempt; both follow from the task.
func (w *holdWake) meta(r *runDoc) seam.InboxDAGHold {
	m := w.Meta
	if w.Review {
		m.Kind = seam.DAGNoticeReviewHold
		if t := r.task(m.TaskID); t != nil && m.AttemptID == "" {
			m.AttemptID = t.Current
		}
	} else if m.Kind == "" {
		m.Kind = seam.DAGNoticeHold
	}
	return m
}

// itemID is the inbox item the notice becomes. It is made from what the notice
// is about, so admitting one notice twice gives one item.
func (w *holdWake) itemID(r *runDoc) seam.OpaqueID {
	m := w.meta(r)
	digest := sha256.Sum256([]byte(strings.Join([]string{"dag.notice", string(r.RunID), string(m.TaskID), string(m.AttemptID), m.Kind,
		string(m.HoldID), fmt.Sprint(m.Generation), fmt.Sprint(w.Lost)}, "\x00")))
	return seam.OpaqueID(hex.EncodeToString(digest[:16]))
}

// noticeTrue reports whether what the notice tells is still so.
func noticeTrue(r *runDoc, w *holdWake) bool {
	m := w.meta(r)
	t := r.task(m.TaskID)
	if t == nil {
		return false
	}
	a := r.currentAttempt(t)
	switch m.Kind {
	case seam.DAGNoticeHold:
		h := r.hold(m.HoldID)
		return h != nil && h.State == holdOpen
	case seam.DAGNoticeReviewHold:
		reviewer := reviewerOf(r, t)
		return reviewHoldKind(r, t) == holdKindRejected && reviewer.Current == m.HoldID && a != nil && int64(a.Ordinal) == m.Generation
	case seam.DAGNoticeWorktree:
		return heldForWorktree(t) && t.WorktreeHold != nil && int64(t.WorktreeHold.Starts) == m.Generation
	case seam.DAGNoticeStalled:
		return a != nil && a.ID == m.AttemptID && t.State == "pending" && t.QueuedRetry == nil && !r.StopRequested &&
			!a.CancelRequested && a.OperationID == "" && len(a.Results) == 0
	case seam.DAGNoticeOffer:
		_, offered := r.attempt(m.AttemptID)
		return offered != nil && offered.Worktree != nil && offered.Worktree.State == "offer_failed"
	}
	return false
}

func (r *runDoc) hasNotice(w *holdWake) bool {
	key := *w
	key.Lost = 0
	id := key.itemID(r)
	return slices.ContainsFunc(r.HoldWakes, func(have holdWake) bool {
		have.Lost = 0
		return have.itemID(r) == id
	})
}

// oweNotice records a notice in the run copy once. A run submitted from the
// GUI has no orchestrating agent turn: the Board shows its operator the same.
func (r *runDoc) oweNotice(kind string, t *taskDoc, attempt seam.OpaqueID, generation int64, text string) bool {
	w := holdWake{Text: text, Meta: seam.InboxDAGHold{RunID: r.RunID, TaskID: t.ID, AttemptID: attempt, Kind: kind,
		Generation: generation, OwnerID: r.Parent.StandingAgentID}}
	if r.CallerOperationID == "" || r.hasNotice(&w) {
		return false
	}
	r.HoldWakes = append(r.HoldWakes, w)
	return true
}

// keepTrueNotices runs before every run write: it drops the notices whose
// cause is gone and reports whether the copy owes one the prior run did not.
func keepTrueNotices(prior, r *runDoc) (added bool) {
	r.HoldWakes = slices.DeleteFunc(r.HoldWakes, func(w holdWake) bool { return r.CallerOperationID == "" || !noticeTrue(r, &w) })
	for i := range r.HoldWakes {
		added = added || !prior.hasNotice(&r.HoldWakes[i])
	}
	return added
}

// publishNotices tells the parent right after the run write that made the notice.
func (s *Store) publishNotices(runID seam.OpaqueID) {
	ctx, cancel := context.WithTimeout(s.lifetime, 15*time.Second)
	defer cancel()
	_ = s.DeliverParentNotices(ctx, runID) // each refusal is logged and stays owed; the next pass tries again
}

// DeliverParentNotices admits every notice the saved run still owes to its
// parent's inbox. An error says at least one is still owed.
func (s *Store) DeliverParentNotices(ctx context.Context, runID seam.OpaqueID) error {
	var run *runDoc
	if err := s.read(runID, func(r *runDoc) (err error) {
		if slices.ContainsFunc(r.HoldWakes, func(w holdWake) bool { return !w.Admitted && noticeTrue(r, &w) }) {
			run, err = cloneRun(r)
		}
		return err
	}); err != nil || run == nil {
		return err
	}
	admitted := map[seam.OpaqueID]bool{}
	var failed error
	for i := range run.HoldWakes {
		w := &run.HoldWakes[i]
		if w.Admitted || !noticeTrue(run, w) {
			continue
		}
		id := w.itemID(run)
		if err := s.conversations.AdmitDAGHoldWake(ctx, s.lifetime, id, seam.OpaqueID(run.Principal), run.Parent,
			s.configuration.Current().Revision, w.meta(run), seam.TextContent(s.noticeText(ctx, run, w))); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		admitted[id] = true
	}
	if len(admitted) == 0 {
		return failed
	}
	err := s.mutate(runID, func(r *runDoc) error {
		changed := false
		for i := range r.HoldWakes {
			if w := &r.HoldWakes[i]; !w.Admitted && admitted[w.itemID(r)] {
				w.Admitted, changed = true, true
			}
		}
		if !changed {
			return errNoChange
		}
		r.touch()
		return nil
	})
	if err != nil {
		// The next try finds the item in the inbox and adds nothing.
		s.log.Warn("DAG notice admission not saved", "module", "dag", "run_id", runID, "notices", len(admitted), "cause", diagnosticCause(err),
			"error", err.Error(), "effect", "the parent was told; the run still counts the notice as owed and the next pass checks again")
	}
	return errors.Join(failed, err)
}

// ParentNoticeLost takes back a notice that Main moved away from before it was
// read. While its cause is true the run owes it again, to the new Main.
func (s *Store) ParentNoticeLost(_ context.Context, item seam.OpaqueID, hold seam.InboxDAGHold) error {
	owed := false
	err := s.mutate(hold.RunID, func(r *runDoc) error {
		owed = false
		for i := range r.HoldWakes {
			if w := &r.HoldWakes[i]; w.itemID(r) == item && noticeTrue(r, w) {
				w.Admitted, owed = false, true
				w.Lost++
				r.touch()
				return nil
			}
		}
		return errNoChange
	})
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "run_missing" {
		err = nil // an archived or deleted run owes nothing
	}
	if err == nil {
		s.log.Info("DAG notice was not read before Main moved", "module", "dag", "receipt", true, "run_id", hold.RunID, "task_id", hold.TaskID,
			"attempt_id", hold.AttemptID, "kind", hold.Kind, "item_id", item, "cause", "agent_main_changed", "owed_again", owed)
	}
	return err
}

func (s *Store) noticeText(ctx context.Context, run *runDoc, w *holdWake) string {
	task := run.task(w.Meta.TaskID)
	if w.Text != "" {
		return fmt.Sprintf("Run %s (%s), task %s: %s\n\nIDs: run_id=%s task_id=%s", cutText(run.Title, 512), run.RunID, task.Key, w.Text, run.RunID, task.ID)
	}
	text := fmt.Sprintf("Hold on run %s (%s) task %s/%s: %s", cutText(run.Title, 512), run.RunID, task.Key, task.ID, w.Question)
	if w.Evidence != "" {
		text += "\n\nEvidence:\n" + w.Evidence
	}
	if p := w.Proposal; p != nil {
		text += fmt.Sprintf("\n\nProposal (%s): %s\n%s", p.ProposalID, p.Summary, p.Resolution)
	}
	text += fmt.Sprintf("\n\nDAG ruling IDs: run_id=%s task_id=%s hold_id=%s", run.RunID, task.ID, w.Meta.HoldID)
	if w.Review {
		text += "\nActions: accept_anyway, cancel_task"
		hold := s.reviewHold(ctx, run, task)
		if hold != nil && len(hold.RetryChoices) > 0 {
			text += ", retry_at (retry_choice from dag status for this run and task)"
		}
	} else {
		text += "\nAction: rule_hold with run_id, task_id and text (the reply to the worker)."
	}
	return text
}
