package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Dispatch readers over the in-process dispatch-intent book (journal_book.go).
// An accepted operation is one intent: active while it runs, then settled with
// its outcome. Nothing here outlives the process.

func readDispatchFacts(_ context.Context, op seam.OpaqueID) (dispatchFacts, error) {
	in, ok := dispatchIntentFor(string(op))
	if !ok {
		return dispatchFacts{}, nil
	}
	cmd, err := intentCommand(in)
	if err != nil {
		return dispatchFacts{}, err
	}
	return dispatchFacts{Found: true, Active: in.Active, State: in.State, ConversationID: seam.OpaqueID(in.ConversationID),
		ExpectedHeadID: seam.OpaqueID(in.ExpectedHeadID), ExpectedGeneration: int(in.ExpectedGeneration), Command: &cmd}, nil
}

// runningDispatchOf names the operation currently running in a conversation.
func runningDispatchOf(_ context.Context, conversation seam.OpaqueID) (seam.OpaqueID, bool, error) {
	active := activeIntentsFor(string(conversation))
	if len(active) == 0 {
		return "", false, nil
	}
	return seam.OpaqueID(active[0].OperationID), true, nil
}

// conversationActivityCounts counts dispatches, settled operations and
// unsettled work (running, held or uncertain) of one conversation.
func conversationActivityCounts(_ context.Context, conversation seam.OpaqueID) (dispatches, operations, unsettled int, err error) {
	for _, in := range intentsWhere(func(in *dispatchIntent) bool { return in.ConversationID == string(conversation) }) {
		dispatches++
		if in.Active {
			unsettled++
			continue
		}
		operations++
		if unsettledOperationState(in.State) {
			unsettled++
		}
	}
	return dispatches, operations, unsettled, nil
}

// settleInactiveWorkOperation settles a work-origin operation the host no
// longer runs as interrupted.
func settleInactiveWorkOperation(ctx context.Context, s *Store, op string) error {
	in, ok := dispatchIntentFor(op)
	if !ok || !in.Active {
		return nil
	}
	if err := settleInterruptedTx(ctx, intentToInterrupted(in), "conversation.journal", "dispatch_not_in_flight",
		"The prior work operation is no longer active in this host."); err != nil {
		return err
	}
	settleOperationAttempts(seam.OpaqueID(op), string(seam.OutcomeUncertain))
	s.log.Warn("conversation.dispatch.work_operation_settled", "module", "conversation", "operation_id", op,
		"prior_state", in.State, "outcome", seam.OutcomeUncertain, "cause_type", "dispatch_not_in_flight")
	return nil
}

// activeDispatchFor reports whether a dispatch is in flight for the conversation.
func activeDispatchFor(_ context.Context, conversationID seam.OpaqueID) (bool, error) {
	return len(activeIntentsFor(string(conversationID))) > 0, nil
}

// dispatchStateOf reports an operation's dispatch: whether it is active and the
// execution mode it was accepted with. found is false when none was admitted.
func dispatchStateOf(_ context.Context, operationID seam.OpaqueID) (active bool, mode string, found bool, err error) {
	in, ok := dispatchIntentFor(string(operationID))
	if !ok {
		return false, "", false, nil
	}
	return in.Active, string(in.Accepted.SelectedBinding.ExecutionMode), true, nil
}

// acceptedDispatchOf returns the accepted record of an operation.
func acceptedDispatchOf(ctx context.Context, operationID seam.OpaqueID) (seam.Accepted, error) {
	accepted, _, err := readAcceptedDispatch(ctx, operationID)
	return accepted, err
}

// abandonDispatch marks an operation's dispatch abandoned-unknown and inactive.
// The provider attempt is left for the caller, which transitions it itself.
func abandonDispatch(_ context.Context, operationID seam.OpaqueID, headID seam.OpaqueID, generation int, reason string) error {
	return abandonIntentAtHead(operationID, headID, generation, reason, time.Now().UTC())
}

// joinDispatchIntent: the in-process dispatch record of an operation.
func joinDispatchIntent(_ context.Context, op seam.OpaqueID) (dispatchIntentView, bool, error) {
	in, ok := dispatchIntentFor(string(op))
	if !ok {
		return dispatchIntentView{}, false, nil
	}
	return dispatchIntentView{ConversationID: in.ConversationID, ExpectedHeadID: in.ExpectedHeadID,
		ExpectedGeneration: int(in.ExpectedGeneration), State: in.State, Active: in.Active,
		OriginJSON: in.OriginJSON, AcceptedJSON: in.AcceptedJSON, CommandJSON: in.CommandJSON}, true, nil
}

// joinCompetingActiveDispatches: active dispatches on a conversation other than one.
func joinCompetingActiveDispatches(_ context.Context, conversation, operation seam.OpaqueID) (int, error) {
	competing := 0
	for _, in := range activeIntentsFor(string(conversation)) {
		if in.OperationID != string(operation) {
			competing++
		}
	}
	return competing, nil
}

// joinAbandonDispatch: mark an active dispatch abandoned_unknown at its head.
func joinAbandonDispatch(_ context.Context, operation, head seam.OpaqueID, generation int, at time.Time) error {
	return abandonIntentAtHead(operation, head, generation, "orphan_owner_released", at)
}

// joinEndpointHasAcceptedWork: whether an endpoint incarnation already owns accepted work.
func joinEndpointHasAcceptedWork(_ context.Context, e seam.SurfaceEndpoint) (bool, error) {
	owned := intentsWhere(func(in *dispatchIntent) bool {
		return in.Origin.Endpoint.EndpointID == e.EndpointID && in.Origin.Endpoint.Generation == e.Generation
	})
	return len(owned) > 0, nil
}

// joinNativeAbandonForSource: the native abandon action reply recorded for a
// source operation (native_orphan_context.go keeps one per operation).
func joinNativeAbandonForSource(_ context.Context, source seam.OpaqueID) (raw, receiptID string, found bool, err error) {
	live.mu.Lock()
	reply, ok := live.abandoned[source]
	live.mu.Unlock()
	if !ok {
		return "", "", false, nil
	}
	encoded, err := json.Marshal(reply)
	if err != nil {
		return "", "", false, fmt.Errorf("conversation: encode native abandonment of %s: %w", source, err)
	}
	return string(encoded), string(reply.ReceiptID), true, nil
}

// requireNoSiblingDispatch fails with a conversation-busy error when any other
// accepted operation is active in the conversation.
func requireNoSiblingDispatch(ctx context.Context, conversation, operation seam.OpaqueID) error {
	competing, err := joinCompetingActiveDispatches(ctx, conversation, operation)
	if err != nil {
		return err
	}
	if competing != 0 {
		return journalError(seam.CodeConversationBusy, "recovery_owned_by_sibling", "Another accepted operation owns this conversation.")
	}
	return nil
}

// removeInboxWorkingTurn deletes the unconsumed tool-round working turn
// (operation, sequence) an inbox item prepared. An absent turn is no change.
func removeInboxWorkingTurn(_ context.Context, operation seam.OpaqueID, sequence uint64) error {
	work.mu.Lock()
	defer work.mu.Unlock()
	turns := work.turns[operation]
	for i, t := range turns {
		if t.turn.Sequence == sequence {
			work.turns[operation] = append(turns[:i:i], turns[i+1:]...)
			return nil
		}
	}
	return nil
}

// joinCommandAdmitted reports whether a command id already belongs to a
// dispatch (operations are dispatch intents in process) or a conversation action.
func joinCommandAdmitted(_ context.Context, commandID seam.OpaqueID) (bool, error) {
	return commandOwnedByDispatchOrAction(commandID), nil
}

// joinCommandTaken reports whether a plan/stop command id is used by another
// action (child stops, conversation actions, dispatches).
func joinCommandTaken(_ context.Context, commandID seam.OpaqueID) (bool, error) {
	return commandOwnedByDispatchOrAction(commandID) || childStopOwnsCommand(commandID), nil
}

// joinActiveDispatch reports the active dispatch reservation of a conversation.
func joinActiveDispatch(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, bool, error) {
	return runningDispatchOf(ctx, conversation)
}

// joinAdmitDispatch records an accepted dispatch in the intent book. It is the
// one admission point for GUI sends and work dispatches.
func joinAdmitDispatch(_ context.Context, cmd seam.SendCommand, accepted seam.Accepted, origin seam.AcceptedOrigin, endpoint seam.SurfaceEndpoint) error {
	origin.Endpoint = endpoint
	cmd.Origin = &origin
	return admitCommandIntent(cmd, accepted)
}

// joinOperationState returns a settled operation's state and terminal time.
// A running operation is not yet an operation outcome, so it is not known.
func joinOperationState(_ context.Context, op seam.OpaqueID) (state string, terminalAt *time.Time, known bool, err error) {
	in, ok := dispatchIntentFor(string(op))
	if !ok || in.Active {
		return "", nil, false, nil
	}
	return in.State, in.TerminalAt, true, nil
}

// joinAcceptedTimes lists accepted dispatch times for a conversation.
func joinAcceptedTimes(_ context.Context, conversation seam.OpaqueID) ([]time.Time, error) {
	var out []time.Time
	for _, in := range intentsWhere(func(in *dispatchIntent) bool { return in.ConversationID == string(conversation) }) {
		out = append(out, in.AcceptedAt)
	}
	return out, nil
}

// joinDispatch reads an accepted dispatch by operation id.
func joinDispatch(_ context.Context, op seam.OpaqueID) (joinDispatchRecord, bool, error) {
	in, ok := dispatchIntentFor(string(op))
	if !ok {
		return joinDispatchRecord{}, false, nil
	}
	cmd, err := intentCommand(in)
	if err != nil {
		return joinDispatchRecord{}, false, err
	}
	origin := in.Origin
	return joinDispatchRecord{State: in.State, Active: in.Active, EffectStartedAt: in.EffectStartedAt, TerminalAt: in.TerminalAt,
		Origin: &origin, Endpoint: in.Origin.Endpoint, Command: cmd}, true, nil
}
