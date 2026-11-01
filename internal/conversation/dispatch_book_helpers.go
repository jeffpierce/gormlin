package conversation

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Helpers over the dispatch-intent book shared by the dispatch readers.

// intentsWhere returns copies of the intents that match, oldest first.
func intentsWhere(match func(*dispatchIntent) bool) []dispatchIntent {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	var out []dispatchIntent
	for _, in := range journal.intents {
		if match(in) {
			out = append(out, *in)
		}
	}
	sortIntents(out)
	return out
}

func sortIntents(out []dispatchIntent) {
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && intentBefore(out[j], out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
}

func intentBefore(a, b dispatchIntent) bool {
	if !a.AcceptedAt.Equal(b.AcceptedAt) {
		return a.AcceptedAt.Before(b.AcceptedAt)
	}
	return a.OperationID < b.OperationID
}

// intentCommand decodes the accepted command an intent retains.
func intentCommand(in dispatchIntent) (seam.SendCommand, error) {
	var cmd seam.SendCommand
	if err := json.Unmarshal([]byte(in.CommandJSON), &cmd); err != nil {
		return cmd, admissionProtocol("dispatch_command_invalid", "The accepted command of operation "+in.OperationID+" cannot be read.")
	}
	return cmd, nil
}

// unsettledOperationState names settled-intent states that still count as
// unsettled work (a held or interrupted outcome needs attention).
func unsettledOperationState(state string) bool {
	switch state {
	case "pending", "accepted", "cancelling", "held", "interrupted":
		return true
	}
	return false
}

// abandonIntentAtHead marks an active dispatch accepted at exactly head and
// generation abandoned_unobserved. Any other state is a changed dispatch.
func abandonIntentAtHead(operation, head seam.OpaqueID, generation int, reason string, at time.Time) error {
	at = at.UTC()
	var prior string
	abandoned := false
	updateDispatchIntent(string(operation), func(d *dispatchIntent) {
		prior = d.State
		if !d.Active || d.ExpectedHeadID != string(head) || d.ExpectedGeneration != int64(generation) {
			return
		}
		d.Active, d.State, d.TerminalAt, d.TerminalReason, abandoned = false, "abandoned_unobserved", &at, reason, true
	})
	if !abandoned {
		slog.Warn("conversation.dispatch.abandon_refused", "module", "conversation", "operation_id", operation,
			"head_id", head, "generation", generation, "prior_state", prior, "reason", reason)
		return orphanHeld("dispatch_changed", "The dispatch is no longer the active reservation at this head.")
	}
	ForgetOperation(operation)
	slog.Info("conversation.dispatch.abandoned", "module", "conversation", "operation_id", operation,
		"head_id", head, "generation", generation, "prior_state", prior, "reason", reason)
	return nil
}

// commandOwnedByDispatchOrAction reports whether a command id belongs to an
// accepted dispatch, an orphan release or a native abandonment.
func commandOwnedByDispatchOrAction(commandID seam.OpaqueID) bool {
	if len(intentsWhere(func(in *dispatchIntent) bool { return in.CommandID == string(commandID) })) > 0 {
		return true
	}
	orphanMem.mu.Lock()
	_, released := orphanMem.releases[commandID]
	orphanMem.mu.Unlock()
	if released {
		return true
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, reply := range live.abandoned {
		if reply.CommandID == commandID {
			return true
		}
	}
	return false
}

// childStopOwnsCommand reports whether any store's child stop used the id.
func childStopOwnsCommand(commandID seam.OpaqueID) bool {
	childStates.mu.Lock()
	states := make([]*childState, 0, len(childStates.byStore))
	for _, st := range childStates.byStore {
		states = append(states, st)
	}
	childStates.mu.Unlock()
	for _, st := range states {
		st.mu.Lock()
		for _, stop := range st.stops {
			if stop.Command.CommandID == commandID {
				st.mu.Unlock()
				return true
			}
		}
		st.mu.Unlock()
	}
	return false
}

// settleOperationAttempts ends an operation's provider attempt in both the
// native continuation book and the recovery book, and drops its live-control
// tool facts. Only a still-pending attempt moves.
func settleOperationAttempts(operation seam.OpaqueID, outcome string) {
	state := attemptState(outcome)
	switch outcome {
	case "recovered_completed", "abandoned_terminal", "abandoned_unobserved":
		state = outcome
	}
	native := transitionProviderAttempt(operation, state)
	f := processFlight
	f.mu.Lock()
	recorded := false
	if a := f.attempts[operation]; a != nil && a.State == "pending" {
		a.State, recorded = state, true
	}
	f.mu.Unlock()
	ForgetOperation(operation)
	slog.Debug("conversation.dispatch.attempts_settled", "module", "conversation", "operation_id", operation,
		"outcome", outcome, "attempt_state", state, "native_attempt_moved", native, "recovery_attempt_moved", recorded)
}

// recordRecoveryAttempt keeps a begun provider attempt where recovery reads it.
func (s *Store) recordRecoveryAttempt(attempt seam.ProviderAttempt, head seam.OpaqueID) {
	cmd := attempt.Command
	authority := attempt.Authority
	s.RecordProviderAttempt(seam.SavedProviderAttempt{OperationID: attempt.OperationID, ConversationID: cmd.ConversationID,
		AcceptedHead: head, Command: &cmd, Authority: &authority, Decision: attempt.Decision, Session: attempt.Session, State: "pending"})
}

// noteToolStartedFrame records the tool calls a kept tool.started stream frame
// names, so live controls from that tool qualify (requireToolStarted).
func noteToolStartedFrame(frame seam.ConversationFrame) {
	if frame.SchemaVersion != seam.SchemaStreamEvent || len(frame.Payload) > maxJournalPayload {
		return
	}
	var event seam.StreamEvent
	if json.Unmarshal(frame.Payload, &event) != nil || event.EventType != seam.StreamToolStarted || event.Delta == nil {
		return
	}
	for _, block := range event.Delta.Blocks {
		if block.ToolCall != nil {
			RecordToolStarted(frame.OperationID, string(block.ToolCall.ID))
		}
	}
}
