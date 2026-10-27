package conversation

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validRolloverStart(in seam.ContextRolloverStart) bool {
	workOrigin := in.Attachment.AttachmentID == ""
	return !(in.CommandID == "" || (!workOrigin && in.Attachment.ConversationID == "") || (workOrigin && in.SourceOperationID == "") || in.ExpectedHeadID == "" || in.ExpectedGeneration < 0 ||
		in.SourceDigest == "" || in.PreparedSession == "" || in.PreparedHandoff == "" || len(in.PreparedSession) > 65536 || len(in.PreparedHandoff) > 65536 || !utf8.ValidString(in.PreparedSession) || !utf8.ValidString(in.PreparedHandoff) ||
		(in.Profile != "" && in.Scope != nil) || (in.Profile == "" && in.Scope == nil) || (in.Trigger != "manual" && in.Trigger != "keyframe-prompted" && in.Trigger != "slash"))
}

// BeginContextRollover records the intent to continue a conversation in a
// clean successor. The intent lives in this process until it commits.
func (s *Store) BeginContextRollover(ctx context.Context, in seam.ContextRolloverStart) (seam.ContextRollover, error) {
	workOrigin := in.Attachment.AttachmentID == ""
	if !validRolloverStart(in) {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_request", "Context rollover needs bounded session and handoff content, command, accepted source, head, trigger and source digest.")
	}
	if in.SourceOperationID != "" && in.Writer.OperationID != string(in.SourceOperationID) {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_writer", "The host writer stamp must name the accepted source operation.")
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	if existing, err := readContextRolloverTx(ctx, nil, in.CommandID); err == nil {
		return existing, nil
	}
	var predecessor seam.ConversationCoordinate
	var err error
	if workOrigin {
		accepted, origin, e := readAcceptedDispatch(ctx, nil, in.SourceOperationID)
		if e != nil {
			return seam.ContextRollover{}, e
		}
		if origin.Work == nil || accepted.OperationID != in.SourceOperationID || accepted.ConversationID == "" {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_work_source", "An attachment-free rollover requires an accepted work-origin operation.")
		}
		predecessor, err = coordinateTx(ctx, nil, accepted.ConversationID)
		if err == nil && (accepted.StandingAgentID != predecessor.StandingAgentID || accepted.ConversationHeadID != in.ExpectedHeadID || accepted.ExpectedConversationGeneration != in.ExpectedGeneration) {
			err = catalogError(seam.CodeConversationActionConflict, "context_rollover_work_source", "The accepted work operation does not name this predecessor head.")
		}
		in.Attachment.ConversationID = accepted.ConversationID
	} else {
		var attachment seam.ConversationAttachment
		attachment, err = validateAttachmentTx(ctx, nil, in.Attachment)
		if err == nil {
			predecessor, err = coordinateTx(ctx, nil, attachment.ConversationID)
		}
	}
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if predecessor.HeadID != in.ExpectedHeadID || predecessor.Generation != in.ExpectedGeneration {
		return seam.ContextRollover{}, catalogError(seam.CodeCatalogStale, "context_rollover_head_changed", "The conversation head changed before rollover intent was recorded.")
	}
	if in.Writer.Principal != string(predecessor.StandingAgentID) {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_writer", "The host writer stamp must name the predecessor's standing agent.")
	}
	if in.SourceOperationID != "" {
		accepted, origin, sourceErr := readAcceptedDispatch(ctx, nil, in.SourceOperationID)
		if sourceErr != nil {
			return seam.ContextRollover{}, sourceErr
		}
		if accepted.OperationID != in.SourceOperationID || accepted.StandingAgentID != predecessor.StandingAgentID || accepted.ConversationID != predecessor.ConversationID || accepted.ConversationHeadID != in.ExpectedHeadID || accepted.ExpectedConversationGeneration != in.ExpectedGeneration ||
			(origin.Work == nil && origin.Endpoint.PrincipalID != in.Attachment.Endpoint.PrincipalID) || (workOrigin && origin.Work == nil) || (!workOrigin && origin.Work != nil) {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_source_provenance", "The source operation was not accepted for this predecessor by this principal.")
		}
	}
	active, running, err := activeDispatchFor(ctx, predecessor.ConversationID)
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
	hub.mu.Lock()
	for _, id := range hub.rolloverOrder {
		if hub.rollovers[id].view.Predecessor.ConversationID == predecessor.ConversationID {
			hub.mu.Unlock()
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_predecessor_taken", "This conversation already has a rollover.")
		}
	}
	now := time.Now().UTC()
	view := seam.ContextRollover{CommandID: in.CommandID, Phase: "started", Trigger: in.Trigger, SourceDigest: in.SourceDigest,
		SourceOperationID: in.SourceOperationID, PreparedSession: in.PreparedSession, PreparedHandoff: in.PreparedHandoff,
		Profile: in.Profile, Scope: in.Scope, Writer: in.Writer, Endpoint: in.Attachment.Endpoint,
		AttachmentID: in.Attachment.AttachmentID, AttachmentRevision: in.Attachment.AttachmentRevision,
		Predecessor: predecessor, CreatedAt: now, UpdatedAt: now}
	hub.rollovers[in.CommandID] = &rolloverRecord{view: view, start: in}
	hub.rolloverOrder = append(hub.rolloverOrder, in.CommandID)
	hub.mu.Unlock()
	s.log.Info("conversation.context_rollover.started", "module", "conversation", "command_id", in.CommandID,
		"predecessor_conversation_id", predecessor.ConversationID, "head_id", predecessor.HeadID, "generation", predecessor.Generation, "trigger", in.Trigger)
	return view, nil
}
