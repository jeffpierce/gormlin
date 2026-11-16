package review

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// approvalNotes keeps, per proposed change, the decision last written to the
// log, so each decision is written once when it is first made or when it
// changes (the owner's access level changed), not on every review list poll.
type approvalNotes struct {
	mu   sync.Mutex
	last map[seam.OpaqueID]string
}

func (n *approvalNotes) changed(proposal seam.OpaqueID, outcome string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.last == nil {
		n.last = map[seam.OpaqueID]string{}
	}
	if n.last[proposal] == outcome {
		return false
	}
	n.last[proposal] = outcome
	return true
}

// noteApproval writes whether a task's proposed change is offered for the
// person's approval and the access level that decided it.
func (s *Store) noteApproval(ctx context.Context, view *seam.ReviewProposal, read ownerTierRead) {
	outcome := "offered:" + string(read.tier.Tier)
	switch {
	case read.err != nil:
		outcome = "offered:level_unreadable"
	case !view.NeedsPerson:
		outcome = "not_offered:" + string(read.tier.Tier)
	}
	if !s.approvalNotes.changed(view.ID, outcome) {
		return
	}
	log := s.logger()
	fields := []any{"module", "review", "receipt", true, "run_id", view.RunID, "task_id", view.TaskID, "proposal_id", view.ID}
	switch {
	case read.err != nil:
		log.WarnContext(ctx, "review proposal offered for approval: the run owner's access level could not be read", append(fields,
			"effect", "offered_for_approval", "cause", read.err.Error())...)
	case !view.NeedsPerson:
		log.InfoContext(ctx, "review proposal does not need approval: the run owner has Full access", append(fields,
			"access_level", read.tier.Tier, "access_source", read.tier.Source, "config_revision", read.tier.ConfigRevision.String(),
			"effect", "stays_on_task_branch_not_landed")...)
	default:
		log.InfoContext(ctx, "review proposal offered for approval", append(fields,
			"access_level", read.tier.Tier, "access_source", read.tier.Source, "config_revision", read.tier.ConfigRevision.String(),
			"effect", "offered_for_approval")...)
	}
}
