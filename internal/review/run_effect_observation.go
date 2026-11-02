package review

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func observeRunEffects(ctx context.Context, proposal Proposal, receipt *RunEffectReceipt, reverting, repair bool) seam.ReviewRecovery {
	out := seam.ReviewRecovery{State: "unresolved", Reason: "Each repository has its own retained effect and observation."}
	allDone, allAbsent, repairable, unresolved := true, true, false, false
	for i := range receipt.Repositories {
		item := &receipt.Repositories[i]
		view := RunEffectReceipt{Repositories: []RunRepositoryEffect{*item}}.project()[0]
		if item.State == "completed" {
			view.State = "landed"
			if reverting {
				view.State = "reverted"
			}
			view.Reason = "The exact completed repository effect is retained."
			allAbsent = false
		} else if reverting && item.Revert == nil {
			if item.State == "not_applied" {
				view.State = "not_applied"
				view.Reason = "No landed repository effect was selected for this explicit inverse."
			} else {
				view.State, allDone, allAbsent = "unresolved", false, false
				unresolved = true
			}
		} else {
			part := runRepositoryProposal(proposal, i)
			var observed seam.ReviewRecovery
			var err error
			if reverting {
				observed, err = ObserveRevert(ctx, part, *item.Revert)
				if err == nil && repair && observed.State == "revert_repair_available" {
					observed, err = FinishRevert(ctx, part, *item.Revert)
				}
			} else {
				observed, err = ObserveLanding(ctx, part, item.Landing)
				if err == nil && repair && observed.State == "index_repair_available" {
					observed, err = RepairLandingIndex(ctx, part, item.Landing)
				}
			}
			if err != nil {
				observed.State, observed.Reason = "unresolved", err.Error()
			}
			view.State, view.Reason, view.ObservedHead = seam.ReviewRepositoryState(observed.State), observed.Reason, observed.ObservedHead
			item.State, item.Reason = "interrupted", observed.Reason
			switch observed.State {
			case "landed", "reverted":
				item.State, item.Reason = "completed", ""
				if reverting {
					item.Revert.IndexApplied, item.Revert.WorkingApplied = true, true
				} else {
					item.Landing.IndexApplied = true
				}
			case "not_applied":
				item.State = "not_applied"
			default:
				allDone = false
				if observed.State == "unresolved" {
					unresolved = true
				}
				if observed.State == "index_repair_available" || observed.State == "revert_repair_available" {
					repairable = true
				}
			}
			if observed.State == "not_applied" {
				allDone = false
			} else {
				allAbsent = false
			}
			view.IndexApplied = item.Landing.IndexApplied
			if reverting {
				view.IndexApplied, view.WorkingApplied = item.Revert.IndexApplied, item.Revert.WorkingApplied
			}
		}
		out.RepositoryResults = append(out.RepositoryResults, view)
	}
	if allDone {
		out.State = "landed"
		if reverting {
			out.State = "reverted"
		}
	} else if allAbsent {
		out.State = "not_applied"
	} else if repairable {
		out.State = "index_repair_available"
		if reverting {
			out.State = "revert_repair_available"
		}
	} else if !unresolved {
		out.State = "partially_landed"
		if reverting {
			out.State = "partially_reverted"
		}
	}
	return out
}

func (h *Host) inspectRunRecovery(ctx context.Context, proposal Proposal, reverting bool) (seam.ReviewReply, error) {
	action := "approve"
	if reverting {
		action = "revert"
	}
	receipt, err := h.readRunEffects(ctx, proposal, action)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	observation := observeRunEffects(ctx, proposal, &receipt, reverting, false)
	view := project(proposal)
	return seam.ReviewReply{Proposal: &view, Recovery: &observation}, nil
}
