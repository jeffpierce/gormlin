package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaConversationCatalog       = "gormlin.conversation.catalog.v1"
	SchemaConversationNew           = "gormlin.conversation.new.v1"
	SchemaConversationRename        = "gormlin.conversation.rename.v1"
	SchemaAgentConversationNew      = "gormlin.conversation.agent_new.v1"
	SchemaConversationResume        = "gormlin.conversation.resume.v1"
	SchemaConversationPromote       = "gormlin.conversation.promote.v1"
	SchemaConversationDetach        = "gormlin.conversation.detach.v1"
	SchemaConversationDuplicate     = "gormlin.conversation.duplicate.v1"
	SchemaConversationTabPreference = "gormlin.conversation.tab-preference.v1"
	SchemaConversationHydrate       = "gormlin.conversation.hydrate.v1"
	SchemaConversationFrames        = "gormlin.conversation.frames.v1"
	SchemaConversationAck           = "gormlin.conversation.ack.v1"
)

func init() {
	for _, schema := range []string{SchemaAgentConversationNew, SchemaConversationNew, SchemaConversationRename, SchemaConversationResume, SchemaConversationPromote, SchemaConversationDetach, SchemaConversationDuplicate, SchemaConversationTabPreference, SchemaConversationAck} {
		schemaTable[KindCommand][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	for _, schema := range []string{SchemaConversationCatalog, SchemaConversationHydrate, SchemaConversationFrames} {
		schemaTable[KindQuery][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func isConversationSchema(schema string) bool {
	if isInboxSchema(schema) || schema == SchemaConversationBranch || isConversationArchiveSchema(schema) {
		return true
	}
	switch schema {
	case SchemaNativeCatalog, SchemaNativeRefresh, SchemaAgentConversationNew, SchemaConversationCatalog, SchemaConversationNew, SchemaConversationRename, SchemaConversationResume, SchemaConversationPromote, SchemaConversationDetach, SchemaConversationDuplicate, SchemaConversationTabPreference, SchemaConversationHydrate, SchemaConversationFrames, SchemaConversationAck:
		return true
	}
	return false
}

func (r *Router) routeConversation(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Conversations == nil || deps.Journal == nil || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Conversation workflow is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		body, err := conversationRequest(ctx, env, deps, log)
		if err != nil {
			log.Warn("conversation request rejected", "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeRouteUnavailable))
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func conversationRequest(ctx context.Context, env Envelope, deps Deps, log *slog.Logger) (any, error) {
	if isInboxSchema(env.SchemaVersion) {
		return conversationInboxRequest(ctx, env, deps)
	}
	if isConversationArchiveSchema(env.SchemaVersion) {
		return conversationArchiveRequest(ctx, env, deps, log)
	}
	if env.SchemaVersion == SchemaConversationBranch {
		return conversationBranchRequest(ctx, env, deps)
	}
	decode := func(target any) error {
		if err := json.Unmarshal(env.Payload, target); err != nil {
			return seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Malformed conversation request."}
		}
		return nil
	}
	switch env.SchemaVersion {
	case SchemaNativeCatalog, SchemaNativeRefresh:
		return nativeCatalogRequest(ctx, env, deps)
	case SchemaConversationCatalog:
		var q seam.ConversationCatalogQuery
		if err := decode(&q); err != nil {
			return nil, err
		}
		return deps.Conversations.QueryConversations(ctx, q)
	case SchemaAgentConversationNew:
		var c seam.NewAgentConversationCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		control, ok := deps.Conversations.(seam.AgentConversationControl)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Agent conversations are unavailable."}
		}
		return control.NewAgentConversation(ctx, c)
	case SchemaConversationNew:
		var c seam.NewConversationCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.Conversations.NewConversation(ctx, c)
	case SchemaConversationRename:
		var c seam.RenameConversationCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.Conversations.RenameConversation(ctx, c)
	case SchemaConversationResume:
		var c seam.ResumeConversationCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.Conversations.ResumeConversation(ctx, c)
	case SchemaConversationPromote:
		var c seam.PromoteConversationCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.Conversations.PromoteConversation(ctx, c)
	case SchemaConversationDetach:
		var c seam.DetachConversationCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.Conversations.DetachConversation(ctx, c)
	case SchemaConversationDuplicate, SchemaConversationTabPreference:
		presentation, ok := deps.Conversations.(seam.ConversationPresentationStore)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Conversation tab actions are unavailable."}
		}
		if env.SchemaVersion == SchemaConversationDuplicate {
			var c seam.DuplicateConversationCommand
			if err := decode(&c); err != nil {
				return nil, err
			}
			c.Endpoint = *deps.Endpoint
			return presentation.DuplicateConversation(ctx, c)
		}
		var c seam.ConversationTabPreferenceCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return presentation.SetConversationTabPreference(ctx, c)
	case SchemaConversationHydrate, SchemaConversationFrames, SchemaConversationAck:
		var q struct {
			seam.AttachmentCoordinate
			AfterSequence   int64 `json:"after_sequence"`
			ThroughSequence int64 `json:"through_sequence"`
			Limit           int   `json:"limit"`
		}
		if err := decode(&q); err != nil {
			return nil, err
		}
		q.Endpoint = *deps.Endpoint
		if env.SchemaVersion == SchemaConversationAck {
			err := deps.Journal.AcknowledgeFrames(ctx, q.AttachmentCoordinate, q.ThroughSequence)
			return map[string]any{"acknowledged_sequence": q.ThroughSequence}, err
		}
		if env.SchemaVersion == SchemaConversationFrames {
			page, err := deps.Journal.ReadFrames(ctx, q.AttachmentCoordinate, q.AfterSequence, q.Limit)
			if err != nil {
				return nil, err
			}
			page.Frames, err = pageFrames(page.Frames)
			return page, err
		}
		h, err := deps.Journal.HydrateConversation(ctx, q.AttachmentCoordinate)
		if err != nil {
			return nil, err
		}
		// The stored conversation snapshot supplies the selected route. Effort is
		// inherited from live conversation/Admin preferences, so resolve that
		// projection through the same authority as the model-choice read route.
		if h.ModelChoice != nil {
			store, ok := deps.Conversations.(seam.ConversationModelChoiceStore)
			if ok {
				choice, choiceErr := readEffectiveConversationChoice(ctx, deps, store, q.ConversationID, log)
				if choiceErr != nil {
					log.Warn("conversation hydration model choice unavailable", "module", "bridge",
						"conversation_id", q.ConversationID, "cause", typedCode(choiceErr, "unavailable"), "error", choiceErr.Error())
					h.ModelChoice = nil
				} else {
					h.ModelChoice = &choice
				}
			} else {
				log.Warn("conversation hydration model choice unavailable", "module", "bridge",
					"conversation_id", q.ConversationID, "cause", "store_unavailable")
				h.ModelChoice = nil
			}
		}
		frames, err := pageFrames(h.PendingFrames)
		if err != nil {
			return nil, err
		}
		return map[string]any{"attachment": h.Attachment, "transcript": transcriptPage(h.Transcript), "snapshot_sequence": h.SnapshotSequence, "pending_frames": frames, "dispatches": h.Dispatches, "legacy_transcript_coverage": h.LegacyTranscriptCoverage, "model_choice": h.ModelChoice}, nil
	}
	return nil, fmt.Errorf("unsupported conversation schema")
}

func transcriptPage(t seam.Transcript) map[string]any {
	return map[string]any{"conversation_id": t.Conversation.ConversationID, "standing_agent_id": t.Conversation.StandingAgentID, "head_id": t.Conversation.HeadID, "generation": t.Conversation.Generation, "messages": t.Entries}
}

func pageFrames(frames []seam.ConversationFrame) ([]seam.ConversationFrame, error) {
	out := make([]seam.ConversationFrame, 0, len(frames))
	for _, f := range frames {
		var body any
		if f.SchemaVersion == seam.SchemaStreamEvent {
			var event seam.StreamEvent
			if err := json.Unmarshal(f.Payload, &event); err != nil {
				return nil, err
			}
			event.Delivery = &f.FrameCoordinate
			body = pageStreamView(event)
		} else {
			var event map[string]any
			if err := json.Unmarshal(f.Payload, &event); err != nil {
				return nil, err
			}
			event["delivery"] = f.FrameCoordinate
			body = event
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		f.Payload = raw
		out = append(out, f)
	}
	return out, nil
}

func bindSendOrigin(raw json.RawMessage, deps Deps, cmd *seam.SendCommand) error {
	if deps.Endpoint == nil {
		return nil
	} // Legacy in-process callers have no GUI endpoint.
	if (cmd.RouteModel == nil && cmd.ExpectedBinding == nil) ||
		(cmd.RouteModel != nil && (cmd.ExpectedBinding != nil || cmd.ModelBindingID != "")) {
		return seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message: "Send requires one exact provider binding or route/model choice."}
	}
	var p struct {
		AttachmentID       seam.OpaqueID `json:"attachment_id"`
		AttachmentRevision int64         `json:"attachment_revision"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if p.AttachmentID == "" || p.AttachmentRevision < 1 {
		return seam.TypedError{Code: seam.CodeAttachmentStale, Message: "Send requires its exact open conversation attachment."}
	}
	cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: *deps.Endpoint, AttachmentID: p.AttachmentID, AttachmentRevision: p.AttachmentRevision, ConversationID: cmd.ConversationID}}
	return nil
}
