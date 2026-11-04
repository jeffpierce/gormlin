package review

import (
	"context"
	"errors"
	"time"
)

func (h *Host) executeRunRevert(task string, proposal Proposal) {
	receipt, err := h.readRunEffectTask(h.ctx, task, proposal)
	if err != nil {
		h.log.Error("whole-run inverse receipt unavailable", "module", "review", "task_id", task, "cause", err, "effect", "whole-run effect stopped; inspect its receipt")
		return
	}
	coAuthors := h.currentCoAuthors()
	h.logLandingAttribution(task, proposal, coAuthors)
	for i := range receipt.Repositories {
		item := &receipt.Repositories[i]
		if h.ctx.Err() != nil {
			for j := i; j < len(receipt.Repositories); j++ {
				if receipt.Repositories[j].State == "pending" {
					receipt.Repositories[j].State, receipt.Repositories[j].Reason = "not_applied", "Host stopped before this repository inverse began."
				}
			}
			break
		}
		if item.Revert == nil || item.State == "completed" {
			continue
		}
		part := runRepositoryProposal(proposal, i)
		ctx, cancel := context.WithTimeout(h.ctx, 3*time.Minute)
		item.State = "running"
		if err := h.saveRunEffects(ctx, task, proposal, receipt); err != nil {
			cancel()
			return
		}
		recorded := false
		landing, effectErr := landWithCheckAttributed(ctx, inverseProposal(part, *item.Revert), func(ctx context.Context) error {
			ref, err := gitText(ctx, item.Repository, "symbolic-ref", "--quiet", "HEAD")
			if err != nil || ref != item.Revert.Ref {
				return errors.New("review: checked-out branch changed before inverse")
			}
			return checkInverseCurrent(ctx, item.Revert.Snapshot)
		}, coAuthors, func(before LandingReceipt) error {
			item.Revert.LandingReceipt, item.State = before, "ref_pending"
			err := h.saveRunEffects(ctx, task, proposal, receipt)
			recorded = err == nil
			return err
		})
		if landing.Ref != "" {
			item.Revert.LandingReceipt = landing
		}
		if effectErr == nil {
			var observedState string
			observation, err := FinishRevert(ctx, part, *item.Revert)
			observedState, effectErr = string(observation.State), err
			if effectErr == nil && observedState != "reverted" {
				effectErr = errors.New(observation.Reason)
			}
			item.Revert.WorkingApplied = effectErr == nil
		}
		cancel()
		item.State, item.Reason = "completed", ""
		if effectErr != nil {
			item.State, item.Reason = "failed", effectErr.Error()
			if recorded {
				item.State = "interrupted"
			}
		}
		settle, stop := context.WithTimeout(context.Background(), 5*time.Second)
		err = h.saveRunEffects(settle, task, proposal, receipt)
		stop()
		if err != nil {
			h.log.Error("whole-run inverse result unavailable", "module", "review", "task_id", task, "location_id", item.LocationID, "cause", err, "effect", "whole-run effect stopped; inspect its receipt")
			return
		}
	}
	if err := h.settleRunEffects(task, proposal, receipt, true); err != nil {
		h.log.Error("whole-run inverse settlement unavailable", "module", "review", "task_id", task, "cause", err, "effect", "whole-run effect stopped; inspect its receipt")
	}
}
