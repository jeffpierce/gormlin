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

// The three decisions the host makes about the continuation turn.
const (
	// compactionContinued: the host started the continuation turn.
	compactionContinued = "continued"
	// compactionInboxPending: queued input already gives this chat its turn.
	compactionInboxPending = "inbox_already_pending"
	// compactionOperatorSlash: the operator's /compact leaves the next turn
	// to the operator.
	compactionOperatorSlash = "operator_slash"
)

// continueAfterControlledCompaction decides what the chat does after an
// in-place controlled compaction committed, and starts the continuation turn
// when nothing else will. One command id gets at most one continuation turn,
// so a later pass that finishes the same command again never starts a second
// one.
func (a *Authority) continueAfterControlledCompaction(ctx context.Context, op *opState, result seam.ContextRollover) {
	command := result.CommandID
	conversation := result.Predecessor.ConversationID
	if result.Trigger == "slash" {
		// The operator's /compact is the operator's turn: nothing the host
		// starts here, and the card's promise is unchanged.
		a.logCompactionContinuation(result, compactionOperatorSlash, "", false)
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
		a.logCompactionContinuation(result, compactionInboxPending, "", false)
		return
	}
	operation, claimed := a.claimControlledContinuation(command)
	if !claimed {
		// This command already has its continuation turn.
		a.logCompactionContinuation(result, compactionContinued, operation, true)
		return
	}
	operation, err = a.startControlledContinuation(ctx, op, result)
	if err != nil {
		a.releaseControlledContinuation(command)
		a.log.Warn("message: controlled compaction continuation not started", "module", "message", "receipt", true,
			"decision_point", "controlled_compaction_continuation", "command_id", command, "conversation_id", conversation,
			"decision", compactionContinued, "cause", typedCauseType(err), "cause_message", err.Error(),
			"effect", "the chat stays idle until the operator types")
		return
	}
	a.noteControlledContinuation(command, operation)
	a.logCompactionContinuation(result, compactionContinued, operation, false)
}

// startControlledContinuation admits one continuation turn for the compacted
// chat. It is an ordinary host turn: the same admission path a queued item
// takes, with the host's own text as the input.
func (a *Authority) startControlledContinuation(ctx context.Context, op *opState, result seam.ContextRollover) (seam.OpaqueID, error) {
	conversation := result.Predecessor.ConversationID
	coord := seam.AttachmentCoordinate{Endpoint: result.Endpoint, AttachmentID: result.AttachmentID,
		AttachmentRevision: result.AttachmentRevision, ConversationID: conversation}
	cmd := seam.SendCommand{
		Envelope:          seam.Envelope{SchemaVersion: seam.SchemaSendCommand},
		CommandID:         seam.NewOpaqueID(),
		MessageID:         seam.NewOpaqueID(),
		MessageGeneration: seam.FirstMessageGeneration,
		StandingAgentID:   op.standingAgentID,
		ConversationID:    conversation,
		Input:             seam.TextContent(compactionContinuationText),
		Stream:            true,
	}
	// The host wrote this input, not the operator: the same non-operator
	// origin an idle wake carries, so the transcript shows it as host-authored
	// text rather than as a message from the operator.
	hostAuthored := false
	cmd.Origin = &seam.AcceptedOrigin{Kind: seam.WriterKindLocalGUI, AttachmentCoordinate: coord, InboxOperator: &hostAuthored}
	if err := a.applyContinuationRoute(ctx, &cmd, op, coord); err != nil {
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

// applyContinuationRoute gives the continuation turn the route this chat
// uses: the conversation's own choice, else the route the compacted turn
// itself ran on. Admission resolves the route again against the live
// configuration.
func (a *Authority) applyContinuationRoute(ctx context.Context, cmd *seam.SendCommand, op *opState, coord seam.AttachmentCoordinate) error {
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
		if op.routeModel != nil {
			intent := op.routeModel.RouteModelIntent
			cmd.RouteModel = &intent
		} else if op.binding.ModelBindingID != "" {
			cmd.ModelBindingID = op.binding.ModelBindingID
			cmd.ExecutionMode = op.binding.ExecutionMode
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

// claimControlledContinuation reserves the one continuation turn of one
// compaction command. The returned operation id is the one an earlier attempt
// started, if any.
func (a *Authority) claimControlledContinuation(command seam.OpaqueID) (seam.OpaqueID, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.controlledContinuations == nil {
		a.controlledContinuations = map[seam.OpaqueID]seam.OpaqueID{}
	}
	operation, claimed := a.controlledContinuations[command]
	if claimed {
		return operation, false
	}
	a.controlledContinuations[command] = ""
	return "", true
}

// noteControlledContinuation records the operation id of the started turn.
func (a *Authority) noteControlledContinuation(command, operation seam.OpaqueID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.controlledContinuations[command] = operation
}

// releaseControlledContinuation hands the command back when no turn started:
// the attempt failed, so a later pass may try again. A turn that did start is
// never released.
func (a *Authority) releaseControlledContinuation(command seam.OpaqueID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.controlledContinuations, command)
}

// logCompactionContinuation is the one receipt of the decision.
func (a *Authority) logCompactionContinuation(result seam.ContextRollover, decision string, operation seam.OpaqueID, already bool) {
	attrs := []any{"module", "message", "receipt", true, "decision_point", "controlled_compaction_continuation",
		"command_id", result.CommandID, "conversation_id", result.Predecessor.ConversationID,
		"decision", decision, "trigger", result.Trigger}
	if operation != "" {
		attrs = append(attrs, "operation_id", operation)
	}
	if already {
		attrs = append(attrs, "already_continued", true)
	}
	a.log.Info("message: controlled compaction continuation decided", attrs...)
}

// compactionContinuationSink carries the continuation turn's terminal records.
// No page request stands behind this turn, so the durable frames are how the
// chat learns about it; the log is how the host's own diagnostics see it.
type compactionContinuationSink struct{ authority *Authority }

func (*compactionContinuationSink) Accepted(seam.Accepted) error { return nil }
func (*compactionContinuationSink) Emit(seam.StreamEvent) error  { return nil }

func (s *compactionContinuationSink) Result(ev seam.Result) error {
	s.authority.log.Info("message: controlled compaction continuation turn finished", "module", "message", "receipt", true,
		"decision_point", "controlled_compaction_continuation", "operation_id", ev.OperationID,
		"conversation_id", ev.ConversationID, "outcome", string(ev.Outcome))
	return nil
}

func (s *compactionContinuationSink) Error(ev seam.ErrorEvent) error {
	s.authority.log.Warn("message: controlled compaction continuation turn failed", "module", "message", "receipt", true,
		"decision_point", "controlled_compaction_continuation", "operation_id", ev.OperationID, "message_id", ev.MessageID,
		"cause", typedCauseType(ev.Error), "cause_message", ev.Error.Message,
		"effect", "the chat stays idle until the operator types")
	return nil
}
