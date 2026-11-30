package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A controlled compaction the agent asked for used to end with the chat idle:
// the in-place closeout drains the inbox, and an empty inbox leaves nobody to
// speak until the operator types (gormlin_bugs:427). The host now starts one
// continuation turn in the same chat, from the handoff it just wrote, through
// the same admission path a queued item already uses.

// compactionContinuationText is the host-authored input of that turn. It is
// the turn's own input in the transcript; the operator did not write it.
const compactionContinuationText = "Controlled compaction finished. Continue from the handoff."

// The decisions the host makes about the continuation turn.
const (
	// compactionContinued: the host started the continuation turn.
	compactionContinued = "continued"
	// compactionInboxPending: queued input already gives this chat its turn.
	compactionInboxPending = "inbox_already_pending"
	// compactionOperatorSlash: the operator's /compact leaves the next turn
	// to the operator.
	compactionOperatorSlash = "operator_slash"
	// compactionAlreadyContinued: this command already has its turn.
	compactionAlreadyContinued = "already_continued"
	// compactionNotStarted: the host tried to start the turn and could not.
	compactionNotStarted = "not_started"
	// compactionCancelled: the turn that asked for the compaction was
	// stopped, so no turn follows it.
	compactionCancelled = "cancelled"
)

// continueAfterControlledCompaction decides what the chat does after an
// in-place controlled compaction committed, and starts the continuation turn
// when nothing else will. One command id gets at most one continuation turn,
// so a later pass that finishes the same command again never starts a second
// one.
func (a *Authority) continueAfterControlledCompaction(ctx context.Context, op *opState, outcome seam.Outcome, result seam.ContextRollover) {
	a.decideCompactionContinuation(ctx, op, outcome, result)
}

// decideCompactionContinuation is the one decision: it either starts the
// continuation turn or says, in one receipt, why it does not.
func (a *Authority) decideCompactionContinuation(ctx context.Context, op *opState, outcome seam.Outcome, result seam.ContextRollover) {
	command := result.CommandID
	conversation := result.Predecessor.ConversationID
	if result.Trigger == "slash" {
		// The operator's /compact is the operator's turn: nothing the host
		// starts here, and the card's promise is unchanged.
		a.logCompactionContinuation(result, compactionOperatorSlash, "")
		return
	}
	if cause := a.continuationStopCause(op, outcome); cause != "" {
		// The operator stopped the turn, or the host is shutting down. The
		// compaction still commits; the chat must not start talking again.
		a.noteControlledContinuationStopped(command)
		a.logCompactionContinuationStopped(result, cause)
		return
	}
	pending, err := a.pendingInboxItems(ctx, conversation)
	if err != nil {
		a.log.Warn("message: controlled compaction continuation could not read the queue", "module", "message", "receipt", true,
			"decision_point", "controlled_compaction_continuation", "command_id", command, "conversation_id", conversation,
			"cause", typedCauseType(err), "effect", "no continuation turn is started; the chat stays idle until the operator types")
		return
	}
	if len(pending) > 0 {
		// Queued input already gives this chat its turn: scheduleInbox starts
		// it. A second turn would be two turns for one chat.
		a.logCompactionContinuation(result, compactionInboxPending, "")
		return
	}
	state, fresh := a.claimControlledContinuation(command)
	if !fresh {
		if state.stopped {
			// The turn that asked for this compaction was stopped, so a later
			// pass that finishes the command starts nothing either.
			a.logCompactionContinuationStopped(result, "the turn that asked for this compaction was stopped")
			return
		}
		// This command already has its continuation turn.
		a.logCompactionContinuation(result, compactionAlreadyContinued, state.operation)
		return
	}
	operation, err := a.startControlledContinuation(ctx, op, result)
	if err != nil {
		a.releaseControlledContinuation(command)
		a.log.Warn("message: controlled compaction continuation not started", "module", "message", "receipt", true,
			"decision_point", "controlled_compaction_continuation", "command_id", command, "conversation_id", conversation,
			"decision", compactionNotStarted, "cause", typedCauseType(err), "cause_message", err.Error(),
			"effect", "the chat stays idle until the operator types")
		return
	}
	a.noteControlledContinuationStarted(command, operation)
	a.logCompactionContinuation(result, compactionContinued, operation)
}

// continuationStopCause names why the host must not start a turn after this
// compaction: the operator stopped the turn that asked for it, or the host is
// shutting down. An empty cause means the chat may continue.
func (a *Authority) continuationStopCause(op *opState, outcome seam.Outcome) string {
	if op != nil {
		a.mu.Lock()
		cancelRequested, shutdown, cause := op.cancelRequested, op.shutdownCancellation, op.cancellationCause
		a.mu.Unlock()
		if outcome == seam.OutcomeCancelled {
			if cause != "" {
				return string(cause)
			}
			return "the turn was cancelled"
		}
		if cancelRequested {
			if shutdown {
				return "the host is shutting down"
			}
			if cause != "" {
				return string(cause)
			}
			return "the operator stopped the turn"
		}
	}
	return a.closingCause()
}

// closingCause names the host's own shutdown: the host starts no new turn
// while it is closing.
func (a *Authority) closingCause() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return "the host is closing"
	}
	return ""
}

// startControlledContinuation admits one continuation turn for the compacted
// chat. It is an ordinary host turn: the same admission path a queued item
// takes, with the host's own text as the input.
func (a *Authority) startControlledContinuation(ctx context.Context, op *opState, result seam.ContextRollover) (seam.OpaqueID, error) {
	conversation := result.Predecessor.ConversationID
	coord := seam.AttachmentCoordinate{Endpoint: result.Endpoint, AttachmentID: result.AttachmentID,
		AttachmentRevision: result.AttachmentRevision, ConversationID: conversation}
	route := a.continuationRoute(op, result)
	cmd := seam.SendCommand{
		Envelope:          seam.Envelope{SchemaVersion: seam.SchemaSendCommand},
		CommandID:         seam.NewOpaqueID(),
		MessageID:         seam.NewOpaqueID(),
		MessageGeneration: seam.FirstMessageGeneration,
		StandingAgentID:   route.standingAgent,
		ConversationID:    conversation,
		Input:             seam.TextContent(compactionContinuationText),
		Stream:            true,
	}
	// The host wrote this input, not the operator: the same non-operator
	// origin an idle wake carries, so the transcript shows it as host-authored
	// text rather than as a message from the operator.
	hostAuthored := false
	cmd.Origin = &seam.AcceptedOrigin{Kind: seam.WriterKindLocalGUI, AttachmentCoordinate: coord, InboxOperator: &hostAuthored}
	if err := a.applyContinuationRoute(ctx, &cmd, route, coord); err != nil {
		return "", err
	}
	accepted, err := a.Send(ctx, cmd, &compactionContinuationSink{authority: a})
	if accepted.State == seam.AcceptanceAccepted && accepted.OperationID != "" {
		if err != nil {
			// The turn is admitted and running; only its delivery notice failed.
			a.log.Warn("message: controlled compaction continuation accepted but its delivery notice failed", "module", "message", "receipt", true,
				"decision_point", "controlled_compaction_continuation", "operation_id", accepted.OperationID,
				"conversation_id", conversation, "cause", typedCauseType(err),
				"effect", "the continuation turn runs; the chat is not idle")
		}
		return accepted.OperationID, nil
	}
	if err != nil {
		return "", err
	}
	failure := errors.New("the continuation turn was not accepted")
	if accepted.Error != nil {
		failure = *accepted.Error
	}
	return "", failure
}

// compactionRoute is the route a continuation turn runs on.
type compactionRoute struct {
	standingAgent seam.OpaqueID
	routeModel    *seam.RouteModelCoordinate
	binding       seam.BindingCoordinate
}

// continuationRoute is the route the continuation turn runs on: the route the
// compacted turn itself ran on, else the route the host recorded when the
// compaction was requested, else the standing agent the conversation belongs
// to. A recovery pass has no turn of its own, so it uses the recorded route.
func (a *Authority) continuationRoute(op *opState, result seam.ContextRollover) compactionRoute {
	if op != nil {
		return compactionRoute{standingAgent: op.standingAgentID, routeModel: op.routeModel, binding: op.binding}
	}
	state, known := a.controlledContinuationState(result.CommandID)
	if !known {
		return compactionRoute{standingAgent: result.Predecessor.StandingAgentID}
	}
	agent := state.standingAgent
	if agent == "" {
		agent = result.Predecessor.StandingAgentID
	}
	return compactionRoute{standingAgent: agent, routeModel: state.routeModel, binding: state.binding}
}

// applyContinuationRoute gives the continuation turn the route this chat
// uses: the conversation's own choice, else the route the compacted turn
// itself ran on. Admission resolves the route again against the live
// configuration.
func (a *Authority) applyContinuationRoute(ctx context.Context, cmd *seam.SendCommand, route compactionRoute, coord seam.AttachmentCoordinate) error {
	choice := seam.ConversationModelChoice{Source: seam.ConversationModelChoiceSource(seam.ModelChoiceNone)}
	if choices, ok := a.store.(seam.ConversationModelChoiceStore); ok {
		current, err := choices.ReadConversationModelChoice(ctx, coord.Endpoint, coord.ConversationID, nil)
		if err != nil {
			return err
		}
		choice = current
		revision := current.Revision
		cmd.ModelChoiceRevision = &revision
	}
	if choice.RouteModel == nil {
		if route.routeModel != nil {
			intent := route.routeModel.RouteModelIntent
			cmd.RouteModel = &intent
		} else if route.binding.ModelBindingID != "" {
			cmd.ModelBindingID = route.binding.ModelBindingID
			cmd.ExecutionMode = route.binding.ExecutionMode
		}
	}
	source, derived, preserved := selectInboxModelChoice(cmd, choice)
	a.logInboxModelSelection(*cmd, coord, source, derived, preserved)
	return nil
}

// pendingInboxItems reads the queued input of a conversation without claiming
// it: the host reads it to learn whether this chat already has a turn coming.
func (a *Authority) pendingInboxItems(ctx context.Context, conversation seam.OpaqueID) ([]seam.InboxItem, error) {
	lister, ok := a.store.(pendingInboxLister)
	if !ok {
		return nil, errors.New("the conversation inbox reader is unavailable")
	}
	return lister.ListPendingInboxForConversation(ctx, conversation, "")
}

// logCompactionContinuation is the one receipt of the decision.
func (a *Authority) logCompactionContinuation(result seam.ContextRollover, decision string, operation seam.OpaqueID) {
	attrs := []any{"module", "message", "receipt", true, "decision_point", "controlled_compaction_continuation",
		"command_id", result.CommandID, "conversation_id", result.Predecessor.ConversationID,
		"decision", decision, "trigger", result.Trigger}
	if operation != "" {
		attrs = append(attrs, "operation_id", operation)
	}
	a.log.Info("message: controlled compaction continuation decided", attrs...)
}

// logCompactionContinuationStopped says why no turn follows the compaction.
func (a *Authority) logCompactionContinuationStopped(result seam.ContextRollover, cause string) {
	a.log.Warn("message: controlled compaction continuation skipped", "module", "message", "receipt", true,
		"decision_point", "controlled_compaction_continuation", "command_id", result.CommandID,
		"conversation_id", result.Predecessor.ConversationID, "decision", compactionCancelled,
		"trigger", result.Trigger, "cause", cause,
		"effect", "the stopped turn is not resumed; the compacted chat keeps no continuation turn")
}
