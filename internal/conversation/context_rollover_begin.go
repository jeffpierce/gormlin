package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func contextRolloverDigest(in seam.ContextRolloverStart) (string, string, error) {
	canonical := struct {
		CommandID, EndpointID, PrincipalID, HostID, AttachmentID, ConversationID, HeadID, Trigger, SourceDigest string
		EndpointGeneration, AttachmentRevision, ExpectedGeneration                                              int64
		SourceOperationID, PreparedSession, PreparedHandoff, Profile                                            string
		Scope                                                                                                   *seam.PalaceBootstrapScope
		Writer                                                                                                  seam.WriterStamp
	}{string(in.CommandID), string(in.Attachment.Endpoint.EndpointID), string(in.Attachment.Endpoint.PrincipalID), string(in.Attachment.Endpoint.HostID),
		string(in.Attachment.AttachmentID), string(in.Attachment.ConversationID), string(in.ExpectedHeadID), in.Trigger, in.SourceDigest,
		in.Attachment.Endpoint.Generation, in.Attachment.AttachmentRevision, int64(in.ExpectedGeneration), string(in.SourceOperationID), in.PreparedSession, in.PreparedHandoff, in.Profile, in.Scope, in.Writer}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), string(raw), nil
}

func (s *Store) BeginContextRollover(ctx context.Context, in seam.ContextRolloverStart) (seam.ContextRollover, error) {
	workOrigin := in.Attachment.AttachmentID == ""
	if in.CommandID == "" || (!workOrigin && in.Attachment.ConversationID == "") || (workOrigin && in.SourceOperationID == "") || in.ExpectedHeadID == "" || in.ExpectedGeneration < 0 ||
		in.SourceDigest == "" || in.PreparedSession == "" || in.PreparedHandoff == "" || len(in.PreparedSession) > 65536 || len(in.PreparedHandoff) > 65536 || !utf8.ValidString(in.PreparedSession) || !utf8.ValidString(in.PreparedHandoff) ||
		(in.Profile != "" && in.Scope != nil) || (in.Profile == "" && in.Scope == nil) || (in.Trigger != "manual" && in.Trigger != "keyframe-prompted" && in.Trigger != "slash") {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_request", "Context rollover needs bounded session and handoff content, command, accepted source, head, trigger and source digest.")
	}
	if in.SourceOperationID != "" && in.Writer.OperationID != string(in.SourceOperationID) {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_writer", "The host writer stamp must name the accepted source operation.")
	}
	digest, _, err := contextRolloverDigest(in)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	defer tx.Rollback()
	var storedDigest string
	err = tx.QueryRow(ctx, "SELECT request_digest FROM conversation_context_rollovers WHERE command_id=?", string(in.CommandID)).Scan(&storedDigest)
	if err == nil {
		if storedDigest != digest {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_command_reused", "This rollover command already names different immutable input.")
		}
		out, err := readContextRolloverTx(ctx, tx, in.CommandID)
		if err != nil {
			return out, err
		}
		if err = tx.Commit(); err != nil {
			return out, err
		}
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.ContextRollover{}, err
	}
	var predecessor seam.ConversationCoordinate
	if workOrigin {
		accepted, origin, e := readAcceptedDispatch(ctx, tx, in.SourceOperationID)
		if e != nil {
			return seam.ContextRollover{}, e
		}
		if origin.Work == nil || accepted.OperationID != in.SourceOperationID || accepted.ConversationID == "" {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_work_source", "An attachment-free rollover requires an accepted work-origin operation.")
		}
		predecessor, err = coordinateTx(ctx, tx, accepted.ConversationID)
		if err == nil && (accepted.StandingAgentID != predecessor.StandingAgentID || accepted.ConversationHeadID != in.ExpectedHeadID || accepted.ExpectedConversationGeneration != in.ExpectedGeneration) {
			err = catalogError(seam.CodeConversationActionConflict, "context_rollover_work_source", "The accepted work operation does not name this predecessor head.")
		}
		in.Attachment.ConversationID = accepted.ConversationID
	} else {
		var attachment seam.ConversationAttachment
		attachment, err = validateAttachmentTx(ctx, tx, in.Attachment)
		if err == nil {
			predecessor, err = coordinateTx(ctx, tx, attachment.ConversationID)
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
		accepted, origin, sourceErr := readAcceptedDispatch(ctx, tx, in.SourceOperationID)
		if sourceErr != nil {
			return seam.ContextRollover{}, sourceErr
		}
		if accepted.OperationID != in.SourceOperationID || accepted.StandingAgentID != predecessor.StandingAgentID || accepted.ConversationID != predecessor.ConversationID || accepted.ConversationHeadID != in.ExpectedHeadID || accepted.ExpectedConversationGeneration != in.ExpectedGeneration ||
			(origin.Work == nil && origin.Endpoint.PrincipalID != in.Attachment.Endpoint.PrincipalID) || (workOrigin && origin.Work == nil) || (!workOrigin && origin.Work != nil) {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_source_provenance", "The source operation was not accepted for this predecessor by this principal.")
		}
	}
	var activeOperation string
	err = tx.QueryRow(ctx, "SELECT operation_id FROM dispatch_intents WHERE conversation_id=? AND active=1", string(predecessor.ConversationID)).Scan(&activeOperation)
	if err == nil && (in.SourceOperationID == "" || string(in.SourceOperationID) != activeOperation) {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationBusy, "context_rollover_source_operation", "An active operation must be named as the rollover source.")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return seam.ContextRollover{}, err
	}
	if err == nil {
		var opConversation, opHead string
		var opGeneration int
		if e := tx.QueryRow(ctx, "SELECT conversation_id,expected_head_id,expected_generation FROM dispatch_intents WHERE operation_id=?", activeOperation).Scan(&opConversation, &opHead, &opGeneration); e != nil {
			return seam.ContextRollover{}, e
		}
		if opConversation != string(predecessor.ConversationID) || opHead != string(in.ExpectedHeadID) || opGeneration != in.ExpectedGeneration {
			return seam.ContextRollover{}, catalogError(seam.CodeCatalogStale, "context_rollover_source_operation", "The named active operation was admitted against another predecessor head.")
		}
	}
	requestJSON, _ := json.Marshal(struct {
		Request seam.ContextRolloverStart
		Writer  seam.WriterStamp
	}{in, in.Writer})
	attachmentJSON, _ := json.Marshal(contextRolloverAttachment{Endpoint: in.Attachment.Endpoint, AttachmentID: in.Attachment.AttachmentID,
		AttachmentRevision: in.Attachment.AttachmentRevision, ConversationID: in.Attachment.ConversationID})
	scopeJSON, _ := json.Marshal(in.Scope)
	writerJSON, _ := json.Marshal(in.Writer)
	predecessorJSON, _ := json.Marshal(predecessor)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO conversation_context_rollovers(command_id,predecessor_conversation_id,request_json,request_digest,phase,trigger,source_digest,source_operation_id,prepared_session,prepared_handoff,profile,scope_json,writer_json,attachment_json,predecessor_json,created_at,updated_at)
	 VALUES(?,?,?,?, 'started',?,?,?,?,?,?,?,?,?,?,?,?)`, string(in.CommandID), string(predecessor.ConversationID), string(requestJSON), digest, in.Trigger, in.SourceDigest, string(in.SourceOperationID), in.PreparedSession, in.PreparedHandoff, in.Profile, string(scopeJSON), string(writerJSON), string(attachmentJSON), string(predecessorJSON), now, now)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	out, err := readContextRolloverTx(ctx, tx, in.CommandID)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation.context_rollover.started", "module", "conversation", "command_id", in.CommandID,
		"predecessor_conversation_id", predecessor.ConversationID, "head_id", predecessor.HeadID, "generation", predecessor.Generation, "trigger", in.Trigger)
	return out, nil
}
