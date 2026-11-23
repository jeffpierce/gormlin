package review

import (
	"time"
)

// Load reads the retained review runs, settles what the last stop left
// running, and starts the landing executor. It is safe to call from several
// places: one attempt runs at a time, a loaded host answers at once, and a
// failed attempt can be repeated (a request does so every loadRetryEvery).
// The sweep that marks interrupted landings runs inside the first successful
// attempt only, because after it the host is loaded for good.
func (h *Host) Load() error {
	return h.book.gate.run(h.loadOnce)
}

func (h *Host) loadOnce() error {
	started := time.Now()
	b := h.book
	err := h.ctx.Err()
	if err == nil {
		err = b.locked(func() error {
			if e := h.settleInterrupted(); e != nil {
				return e
			}
			// A reader that kept rows from a refused read (run artifacts keeps a
			// run's review as it last read it) reads again when this count moves.
			b.changes.Add(1)
			return nil
		})
	}
	if err != nil {
		h.log.Warn("review load failed", "module", "review", "cause", err.Error(), "elapsed_ms", time.Since(started).Milliseconds(),
			"runs", b.stats.loaded, "sidecars_listed", b.stats.listed,
			"effect", "review reads and writes answer with this cause; the load is tried again by a request after "+loadRetryEvery.String())
		return err
	}
	if err = h.startExecutor(); err != nil {
		h.log.Warn("review load stopped", "module", "review", "cause", err.Error(), "effect", "the host is closing; no landing executor was started")
		return err
	}
	h.log.Info("review load complete", "module", "review", "runs", b.stats.loaded, "bytes", b.stats.bytes,
		"sidecars_listed", b.stats.listed, "elapsed_ms", time.Since(started).Milliseconds())
	return nil
}

// startExecutor runs the landing queue once, unless the host is closing.
func (h *Host) startExecutor() error {
	h.lifeMu.Lock()
	defer h.lifeMu.Unlock()
	if err := h.ctx.Err(); err != nil {
		return err
	}
	if !h.started {
		h.started = true
		h.done.Add(1)
		go h.run()
	}
	h.notify()
	return nil
}

// settleInterrupted marks what was running when the last host stopped. An
// effect that was running then has no retained outcome: its proposal becomes
// interrupted and says so. The book is locked and just read.
func (h *Host) settleInterrupted() error {
	store := h.Store
	if err := store.interruptFeedbackLocked(); err != nil {
		return err
	}
	moved := map[string]bool{}
	for _, a := range store.book.actions {
		if a.State != "running" && a.State != "ref_pending" && a.State != "repairing_revert" && a.State != "cancel_requested" || moved[a.ProposalID] {
			continue
		}
		moved[a.ProposalID] = true
		row, e := store.book.proposal(a.ProposalID, "")
		if e != nil {
			return e
		}
		next := "interrupted"
		if row.Proposal.State == "reverting" || row.Proposal.State == "revert_interrupted" {
			next = "revert_interrupted"
		}
		store.book.move(row, next)
		store.log.Info("review effect interrupted by host stop", "module", "review", "receipt", true, "proposal_id", a.ProposalID, "task_id", a.Task, "action_state", a.State, "state", next)
	}
	for _, a := range store.book.actions {
		switch a.State {
		case "running", "ref_pending", "launching", "reconciling", "repairing_index", "repairing_revert", "cancel_requested":
			store.book.setAction(a, "interrupted", "", "Host stopped before the effect outcome was retained; inspect its exact receipt before another effect.")
		}
	}
	return nil
}
