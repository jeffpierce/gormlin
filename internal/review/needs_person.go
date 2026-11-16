package review

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RunOwnerTier answers the access level the owner of a run resolves to now:
// the conversation that started the run, resolved the way its own turns and
// its composer resolve it.
type RunOwnerTier func(ctx context.Context, run seam.OpaqueID) (seam.ResolvedPermissionTier, error)

var errNoOwnerTier = errors.New("review: the run owner's access level reader is not connected (SetRunOwnerTier)")

// SetRunOwnerTier connects the reader of a run owner's access level. Until it
// is connected every proposed change is offered for the person's approval.
func (s *Store) SetRunOwnerTier(read RunOwnerTier) {
	if s != nil {
		s.ownerTier = read
	}
}

// recoveryStates are the states in which a landing or revert the person
// started waits on him to reconcile it, whatever the access level.
var recoveryStates = map[seam.ReviewProposalState]bool{"failed": true, "interrupted": true,
	"partially_landed": true, "partially_reverted": true, "revert_interrupted": true}

type ownerTierRead struct {
	tier seam.ResolvedPermissionTier
	err  error
}

// markReply sets NeedsPerson on every proposal a review read returns.
func (s *Store) markReply(ctx context.Context, reply *seam.ReviewReply) {
	views := make([]*seam.ReviewProposal, 0, len(reply.Proposals)+1)
	for i := range reply.Proposals {
		views = append(views, &reply.Proposals[i])
	}
	if reply.Proposal != nil {
		views = append(views, reply.Proposal)
	}
	s.markNeedsPerson(ctx, views)
}

// markNeedsPerson sets NeedsPerson on each view. A change needs the person
// when it waits on his decision or on a recovery of what he started. A task's
// proposed change does not when its run's owner has Full access: it stays on
// the task's branch and nothing lands by itself. A whole-run change has no
// task: the person captured it himself, so it waits on him. The level is read
// at each review read, so the owner's current access choice decides; a level
// that cannot be read offers the change for approval.
func (s *Store) markNeedsPerson(ctx context.Context, views []*seam.ReviewProposal) {
	tiers := map[seam.OpaqueID]ownerTierRead{}
	for _, view := range views {
		if view == nil {
			continue
		}
		switch {
		case recoveryStates[view.State]:
			view.NeedsPerson = true
		case view.State != "proposed":
			view.NeedsPerson = false
		case view.TaskID == "":
			view.NeedsPerson = true
		default:
			read, ok := tiers[view.RunID]
			if !ok {
				read = s.readOwnerTier(ctx, view.RunID)
				tiers[view.RunID] = read
			}
			view.NeedsPerson = read.err != nil || read.tier.Tier != seam.PermissionTierFull
			s.noteApproval(ctx, view, read)
		}
	}
}

func (s *Store) readOwnerTier(ctx context.Context, run seam.OpaqueID) ownerTierRead {
	if s == nil || s.ownerTier == nil {
		return ownerTierRead{err: errNoOwnerTier}
	}
	tier, err := s.ownerTier(ctx, run)
	return ownerTierRead{tier: tier, err: err}
}
