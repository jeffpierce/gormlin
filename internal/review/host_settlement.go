package review

// interruptUnsettled closes early-return paths after a successful claim. A
// pre-effect or per-repository save failure must not leave an abandoned running
// action. Keep its latest evidence; never requeue a possibly applied effect.
func (h *Host) interruptUnsettled(task string) {
	err := h.book.with(func() error {
		action, err := h.book.actionByTask(task)
		if err != nil {
			return err
		}
		if action.State != "running" && action.State != "ref_pending" && action.State != "cancel_requested" {
			return nil
		}
		row, err := h.book.proposal(action.ProposalID, "")
		if err != nil {
			return err
		}
		state := "interrupted"
		if action.Action == "revert" {
			state = "revert_interrupted"
		}
		cause := "Review execution stopped before a final outcome was retained. Inspect the exact repository outcome before another effect."
		h.book.setAction(action, "interrupted", "", cause)
		h.book.move(row, state)
		h.log.Warn("review executor stopped without settlement", "module", "review", "task_id", task, "proposal_id", action.ProposalID, "state", state, "effect", "execution interrupted; evidence kept; no automatic effect replay")
		return nil
	})
	if err != nil {
		h.log.Error("review interrupted outcome retention failed", "module", "review", "task_id", task, "cause", err, "effect", "outcome kept in memory for retention retry")
	}
}
