package conversation

import (
	"context"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validRolloverStart(in seam.ContextRolloverStart) bool {
	workOrigin := in.Attachment.AttachmentID == ""
	return !(in.CommandID == "" || (!workOrigin && in.Attachment.ConversationID == "") || (workOrigin && in.SourceOperationID == "") || in.ExpectedHeadID == "" || in.ExpectedGeneration < 0 ||
		len(in.ActiveInput) > seam.MaxHandoffInputBytes || !utf8.ValidString(in.ActiveInput) || in.PreparedSession == "" || in.PreparedHandoff == "" || len(in.PreparedSession) > 65536 || len(in.PreparedHandoff) > 65536 || !utf8.ValidString(in.PreparedSession) || !utf8.ValidString(in.PreparedHandoff) ||
		(in.Profile != "" && in.Scope != nil) || (in.Profile == "" && in.Scope == nil) || (in.Trigger != "manual" && in.Trigger != "keyframe-prompted" && in.Trigger != "slash"))
}

// BeginContextRollover records the intent to continue a conversation in a
// clean successor. The intent lives in this process until it commits.
func (s *Store) BeginContextRollover(ctx context.Context, in seam.ContextRolloverStart) (seam.ContextRollover, error) {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	workOrigin := in.Attachment.AttachmentID == ""
	if !validRolloverStart(in) {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_request", "Context rollover needs bounded session and handoff content, command, accepted source, head, and trigger.")
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	hub.mu.Lock()
	existing := hub.rollovers[in.CommandID]
	if existing != nil {
		stored := existing.start
		// Work-origin starts resolve their conversation from the accepted
		// operation before being retained; callers may retry the original form.
		if in.Attachment.AttachmentID == "" && in.Attachment.ConversationID == "" {
			in.Attachment.ConversationID = stored.Attachment.ConversationID
		}
		matches := reflect.DeepEqual(stored, in)
		pending := existing.preparing
		view := existing.view
		hub.mu.Unlock()
		if !matches {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_command_changed", "This rollover command was already used for a different request.")
		}
		if pending {
			if err := s.prepareContextRollover(ctx, in.CommandID); err != nil {
				return seam.ContextRollover{}, err
			}
			return readContextRollover(ctx, in.CommandID)
		}
		return view, nil
	}
	hub.mu.Unlock()
	var predecessor seam.ConversationCoordinate
	var err error
	if workOrigin {
		accepted, origin, e := readAcceptedDispatch(ctx, in.SourceOperationID)
		if e != nil {
			return seam.ContextRollover{}, e
		}
		if origin.Work == nil || accepted.OperationID != in.SourceOperationID || accepted.ConversationID == "" {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_work_source", "An attachment-free rollover requires an accepted work-origin operation.")
		}
		predecessor, err = readCoordinate(ctx, accepted.ConversationID)
		if err == nil && (accepted.StandingAgentID != predecessor.StandingAgentID || accepted.ConversationHeadID != in.ExpectedHeadID || accepted.ExpectedConversationGeneration != in.ExpectedGeneration) {
			err = catalogError(seam.CodeConversationActionConflict, "context_rollover_work_source", "The accepted work operation does not name this predecessor head.")
		}
		in.Attachment.ConversationID = accepted.ConversationID
	} else {
		var attachment seam.ConversationAttachment
		attachment, err = validateAttachment(ctx, in.Attachment.AttachmentID)
		if err == nil {
			predecessor, err = readCoordinate(ctx, attachment.ConversationID)
		}
	}
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if predecessor.HeadID != in.ExpectedHeadID || predecessor.Generation != in.ExpectedGeneration {
		return seam.ContextRollover{}, catalogError(seam.CodeCatalogStale, "context_rollover_head_changed", "The conversation head changed before rollover intent was recorded.")
	}
	active, running, err := runningDispatchOf(ctx, predecessor.ConversationID)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if running {
		if in.SourceOperationID == "" || in.SourceOperationID != active {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationBusy, "context_rollover_source_operation", "An active operation must be named as the rollover source.")
		}
		facts, factsErr := readDispatchFacts(ctx, active)
		if factsErr != nil {
			return seam.ContextRollover{}, factsErr
		}
		if facts.ConversationID != predecessor.ConversationID || facts.ExpectedHeadID != in.ExpectedHeadID || facts.ExpectedGeneration != in.ExpectedGeneration {
			return seam.ContextRollover{}, catalogError(seam.CodeCatalogStale, "context_rollover_source_operation", "The named active operation was admitted against another predecessor head.")
		}
	}
	if err = s.lockChildCloseout(ctx, "rollover_begin", "command_id", safeLogID(in.CommandID)); err != nil {
		return seam.ContextRollover{}, err
	}
	defer childCloseoutMu.Unlock()
	hub.mu.Lock()
	for _, id := range hub.rolloverOrder {
		if hub.rollovers[id].view.Predecessor.ConversationID == predecessor.ConversationID {
			hub.mu.Unlock()
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_predecessor_taken", "This conversation already has a rollover.")
		}
	}
	now := time.Now().UTC()
	view := seam.ContextRollover{CommandID: in.CommandID, Phase: "started", Trigger: in.Trigger, SourceDigest: in.SourceDigest,
		SourceOperationID: in.SourceOperationID, PreparedSession: in.PreparedSession, PreparedHandoff: in.PreparedHandoff, ActiveInput: in.ActiveInput,
		Profile: in.Profile, Scope: in.Scope, Writer: in.Writer, Endpoint: in.Attachment.Endpoint,
		AttachmentID: in.Attachment.AttachmentID, AttachmentRevision: in.Attachment.AttachmentRevision,
		Predecessor: predecessor, CreatedAt: now, UpdatedAt: now}
	hub.rollovers[in.CommandID] = &rolloverRecord{view: view, start: in, preparing: true}
	hub.rolloverOrder = append(hub.rolloverOrder, in.CommandID)
	hub.mu.Unlock()
	notifyActivityContext(ctx, string(predecessor.ConversationID)) // the tab shows 'Handoff requested'
	s.log.Info("conversation.context_rollover.started", "module", "conversation", "command_id", in.CommandID,
		"predecessor_conversation_id", predecessor.ConversationID, "head_id", predecessor.HeadID, "generation", predecessor.Generation, "trigger", in.Trigger)
	if err = s.finishRolloverPreparation(ctx, in.CommandID, in.SourceOperationID); err != nil {
		return seam.ContextRollover{}, err
	}
	return view, nil
}
