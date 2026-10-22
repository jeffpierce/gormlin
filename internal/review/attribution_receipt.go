package review

func (h *Host) currentCoAuthors() []string {
	if h.coAuthors == nil {
		return nil
	}
	return append([]string(nil), h.coAuthors()...)
}

func (h *Host) logLandingAttribution(task string, proposal Proposal, coAuthors []string) {
	decision, cause := "no_co_author_trailer", "configuration_empty"
	if len(coAuthors) > 0 {
		decision, cause = "configured_co_author_trailers", "operator_configuration"
	}
	h.log.Info("review landing attribution selected", "module", "review",
		"operation_id", task, "task_id", task, "proposal_id", proposal.ID,
		"decision_point", "landing_attribution", "decision", decision,
		"cause", cause, "co_author_count", len(coAuthors))
}
