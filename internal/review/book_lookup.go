package review

// Lookups over the loaded rows. The caller holds the book lock.

func (b *book) proposal(id, principal string) (*proposalRow, error) {
	for _, p := range b.proposals {
		if string(p.Proposal.ID) == id && (principal == "" || p.Principal == principal) {
			return p, nil
		}
	}
	return nil, errNoRow
}

func (b *book) proposalByCall(operation, call string) *proposalRow {
	for _, p := range b.proposals {
		if p.OperationID != "" && p.OperationID == operation && p.ToolCallID == call {
			return p
		}
	}
	return nil
}

func (b *book) actionByCommand(principal, command string) *actionRow {
	for _, a := range b.actions {
		if a.Principal == principal && a.Command == command {
			return a
		}
	}
	return nil
}

func (b *book) actionByTask(task string) (*actionRow, error) {
	for _, a := range b.actions {
		if a.Task == task {
			return a, nil
		}
	}
	return nil, errNoRow
}

// latestAction is the newest action of one of the kinds on a proposal.
func (b *book) latestAction(proposalID, principal string, kinds ...string) (*actionRow, error) {
	for i := len(b.actions) - 1; i >= 0; i-- {
		a := b.actions[i]
		if a.ProposalID != proposalID || (principal != "" && a.Principal != principal) {
			continue
		}
		for _, kind := range kinds {
			if a.Action == kind {
				return a, nil
			}
		}
	}
	return nil, errNoRow
}

func (b *book) countActions(proposalID string, states ...string) int {
	n := 0
	for _, a := range b.actions {
		if a.ProposalID != proposalID || a.Action == "request_changes" {
			continue
		}
		for _, state := range states {
			if a.State == state {
				n++
				break
			}
		}
	}
	return n
}

// activeEffectStates are the action states during which an effect or its
// reconciliation may be running.
var activeEffectStates = []string{"queued", "running", "ref_pending", "reconciling", "repairing_index", "repairing_revert"}
