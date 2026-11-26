package dag

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type holdWake struct {
	Meta     seam.InboxDAGHold
	Question string
	Evidence string
	Proposal *seam.DAGHoldProposal
	Review   bool
}

func (s *Store) publishHoldWake(run *runDoc, notice holdWake) {
	// GUI submissions have no orchestrating agent turn. They already surface
	// their holds to the operator.
	if run.CallerOperationID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(s.lifetime, 15*time.Second)
	defer cancel()
	task := run.task(notice.Meta.TaskID)
	if task == nil {
		s.log.Warn("DAG hold inbox refused", "module", "dag", "receipt", true,
			"run_id", run.RunID, "task_id", notice.Meta.TaskID, "hold_id", notice.Meta.HoldID,
			"generation", notice.Meta.Generation, "cause", "hold_task_missing")
		return
	}
	text := fmt.Sprintf("Hold on run %s (%s) task %s/%s: %s", cutText(run.Title, 512), run.RunID, task.Key, task.ID, notice.Question)
	if notice.Evidence != "" {
		text += "\n\nEvidence:\n" + notice.Evidence
	}
	if p := notice.Proposal; p != nil {
		text += fmt.Sprintf("\n\nProposal (%s): %s\n%s", p.ProposalID, p.Summary, p.Resolution)
	}
	text += fmt.Sprintf("\n\nDAG ruling IDs: run_id=%s task_id=%s hold_id=%s", run.RunID, task.ID, notice.Meta.HoldID)
	if notice.Review {
		text += "\nActions: accept_anyway, cancel_task"
		hold := s.reviewHold(ctx, run, task)
		if hold != nil && len(hold.RetryChoices) > 0 {
			text += ", retry_at (retry_choice from dag status for this run and task)"
		}
	} else {
		text += "\nAction: rule_hold with run_id, task_id and text (the reply to the worker)."
	}
	s.conversations.AdmitDAGHoldWake(ctx, s.lifetime, seam.OpaqueID(run.Principal), run.Parent,
		s.configuration.Current().Revision, notice.Meta, seam.TextContent(text))
}
