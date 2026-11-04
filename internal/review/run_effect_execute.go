package review

import (
	"context"
	"errors"
	"time"
)

func (h *Host) executeRunLanding(task string, proposal Proposal) {
	receipt, err := h.readRunEffectTask(h.ctx, task, proposal)
	if err != nil {
		h.log.Error("whole-run approved receipt unavailable", "module", "review", "task_id", task, "cause", err, "effect", "whole-run effect stopped; inspect its receipt")
		return
	}
	if err := h.saveRunEffects(h.ctx, task, proposal, receipt); err != nil {
		h.log.Error("whole-run initial receipt unavailable", "module", "review", "task_id", task, "cause", err, "effect", "whole-run effect stopped; inspect its receipt")
		return
	}
	coAuthors := h.currentCoAuthors()
	h.logLandingAttribution(task, proposal, coAuthors)
	for i := range receipt.Repositories {
		if h.ctx.Err() != nil {
			for j := i; j < len(receipt.Repositories); j++ {
				if receipt.Repositories[j].State == "pending" {
					receipt.Repositories[j].State, receipt.Repositories[j].Reason = "not_applied", "Host stopped before this repository attempt began."
				}
			}
			break
		}
		item := &receipt.Repositories[i]
		if item.State == "completed" {
			continue
		}
		item.State = "running"
		ctx, cancel := context.WithTimeout(h.ctx, 2*time.Minute)
		if err := h.saveRunEffects(ctx, task, proposal, receipt); err != nil {
			cancel()
			return
		}
		part := runRepositoryProposal(proposal, i)
		recorded := false
		landing, effectErr := landWithCheckAttributed(ctx, part, part.Snapshot.CheckCurrent, coAuthors, func(before LandingReceipt) error {
			item.Landing, item.State = before, "ref_pending"
			err := h.saveRunEffects(ctx, task, proposal, receipt)
			recorded = err == nil
			return err
		})
		cancel()
		item.Landing = landing
		item.State, item.Reason = "completed", ""
		if effectErr != nil {
			item.State, item.Reason = "failed", effectErr.Error()
			if recorded {
				item.State = "interrupted"
			}
		}
		// A failed save after an effect must leave the durable pre-ref
		// receipt intact; stop instead of overwriting/repeating another effect.
		settle, stop := context.WithTimeout(context.Background(), 5*time.Second)
		err := h.saveRunEffects(settle, task, proposal, receipt)
		stop()
		if err != nil {
			h.log.Error("whole-run repository receipt unavailable", "module", "review", "task_id", task, "location_id", item.LocationID, "cause", err, "effect", "whole-run effect stopped; inspect its receipt")
			return
		}
	}
	if err := h.settleRunEffects(task, proposal, receipt, false); err != nil && !errors.Is(err, context.Canceled) {
		h.log.Error("whole-run settlement unavailable", "module", "review", "task_id", task, "cause", err, "effect", "whole-run effect stopped; inspect its receipt")
	}
}
