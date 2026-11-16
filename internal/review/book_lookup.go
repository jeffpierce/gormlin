package review

// Lookups over the loaded rows. The caller holds the book lock.

func (b *book) proposal(id, principal string) (*proposalRow, error) {
	for _, p := range b.proposals {
		if string(p.Proposal.ID) == id {
			return p, nil
		}
	}
	return nil, errNotFound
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
		if a.Command == command {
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
	return nil, errNotFound
}

// latestAction is the newest action of one of the kinds on a proposal.
func (b *book) latestAction(proposalID, principal string, kinds ...string) (*actionRow, error) {
	for i := len(b.actions) - 1; i >= 0; i-- {
		a := b.actions[i]
		if a.ProposalID != proposalID {
			continue
		}
		for _, kind := range kinds {
			if a.Action == kind {
				return a, nil
			}
		}
	}
	return nil, errNotFound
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
var activeEffectStates = []string{"queued", "running", "ref_pending", "cancel_requested", "reconciling", "repairing_index", "repairing_revert"}
