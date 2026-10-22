package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainContextRolloverHandoff persists coordinator-owned Palace receipts and
// the exact bootstrap before any successor is created. Safe to replay.
func (s *Store) RetainContextRolloverHandoff(ctx context.Context, in seam.ContextRolloverCommit) (seam.ContextRollover, error) {
	if in.CommandID == "" || in.SessionMemoryRef == "" || in.HandoffMemoryRef == "" || in.Bootstrap == "" || len(in.Bootstrap) > 2<<20 {
		return seam.ContextRollover{}, catalogError(seam.CodeProtocolUnqualified, "context_rollover_handoff", "Rollover handoff needs durable session and handoff references plus bounded bootstrap content.")
	}
	commitRaw, err := json.Marshal(in)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	defer tx.Rollback()
	var phase, oldCommit string
	err = tx.QueryRow(ctx, `SELECT phase,COALESCE(commit_json,'') FROM conversation_context_rollovers WHERE command_id=?`, string(in.CommandID)).Scan(&phase, &oldCommit)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationMissing, "context_rollover_intent_missing", "The durable rollover intent is unavailable.")
	}
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if phase == "handoff_ready" || phase == "committed" {
		if oldCommit != string(commitRaw) {
			return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_handoff_reused", "The rollover already retained different Palace references or bootstrap content.")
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
	if phase != "started" {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_phase", "The rollover is not ready to retain its handoff.")
	}
	_, err = tx.Exec(ctx, `UPDATE conversation_context_rollovers SET phase='handoff_ready',commit_json=?,session_memory_ref=?,handoff_memory_ref=?,bootstrap=?,updated_at=? WHERE command_id=? AND phase='started'`,
		string(commitRaw), in.SessionMemoryRef, in.HandoffMemoryRef, in.Bootstrap, time.Now().UTC().Format(time.RFC3339Nano), string(in.CommandID))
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
	s.log.Info("conversation.context_rollover.handoff_retained", "module", "conversation", "command_id", in.CommandID,
		"session_memory_ref", in.SessionMemoryRef, "handoff_memory_ref", in.HandoffMemoryRef, "bootstrap_bytes", len(in.Bootstrap))
	return out, nil
}

// CommitContextRollover atomically mints one clean successor and rehomes only
// still-pending inbox rows. The transcript and all uncertain/delivered rows stay
// on the predecessor; no message or dispatch is invented here.
func (s *Store) CommitContextRollover(ctx context.Context, commandID seam.OpaqueID) (seam.ContextRollover, error) {
	// A source operation can remain marked active if the host stopped between
	// its terminal receipt and this rollover commit. Reconcile only that exact
	// operation through the existing liveness owner before taking our writer.
	if err := s.reconcileRolloverSource(ctx, commandID); err != nil {
		return seam.ContextRollover{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	defer tx.Rollback()
	var phase, predecessorID string
	err = tx.QueryRow(ctx, `SELECT phase,predecessor_conversation_id FROM conversation_context_rollovers WHERE command_id=?`, string(commandID)).Scan(&phase, &predecessorID)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationMissing, "context_rollover_intent_missing", "The durable rollover intent is unavailable.")
	}
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if phase == "committed" {
		out, e := readContextRolloverTx(ctx, tx, commandID)
		if e != nil {
			return out, e
		}
		if e = tx.Commit(); e != nil {
			return out, e
		}
		return out, nil
	}
	if phase != "handoff_ready" {
		return seam.ContextRollover{}, catalogError(seam.CodeConversationActionConflict, "context_rollover_handoff_missing", "Durable Palace references and bootstrap must be retained before the successor is minted.")
	}
	var startJSON, attachmentJSON string
	if err = tx.QueryRow(ctx, `SELECT request_json,attachment_json FROM conversation_context_rollovers WHERE command_id=?`, string(commandID)).Scan(&startJSON, &attachmentJSON); err != nil {
		return seam.ContextRollover{}, err
	}
	var saved struct {
		Request seam.ContextRolloverStart
		Writer  seam.WriterStamp
	}
	if err = json.Unmarshal([]byte(startJSON), &saved); err != nil {
		return seam.ContextRollover{}, err
	}
	var persisted contextRolloverAttachment
	if err = json.Unmarshal([]byte(attachmentJSON), &persisted); err != nil {
		return seam.ContextRollover{}, err
	}
	start := saved.Request
	start.Attachment.Endpoint = persisted.Endpoint
	start.Attachment.AttachmentID = persisted.AttachmentID
	start.Attachment.AttachmentRevision = persisted.AttachmentRevision
	start.Attachment.ConversationID = persisted.ConversationID
	current, err := coordinateTx(ctx, tx, seam.OpaqueID(predecessorID))
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if err = rolloverHeadFenceTx(ctx, tx, start, current); err != nil {
		return seam.ContextRollover{}, retainRolloverFailure(ctx, tx, commandID, err)
	}
	var title, titleSource string
	if err = tx.QueryRow(ctx, "SELECT title,title_source FROM conversation_metadata WHERE conversation_id=?", predecessorID).Scan(&title, &titleSource); err != nil {
		return seam.ContextRollover{}, err
	}
	successor, err := createRootWithTitleSourceTx(ctx, tx, current.StandingAgentID, title+" (continued)", titleSource)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	if err = copyRolloverWorkspaceTx(ctx, tx, current.ConversationID, successor.ConversationID); err != nil {
		return seam.ContextRollover{}, err
	}
	if _, err = copyModelChoiceTx(ctx, tx, current.ConversationID, successor.ConversationID); err != nil {
		return seam.ContextRollover{}, err
	}
	if start.Attachment.AttachmentID != "" {
		if err = copyRolloverPresentationTx(ctx, tx, start.Attachment, successor.ConversationID); err != nil {
			return seam.ContextRollover{}, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE conversation_inbox SET conversation_id=? WHERE conversation_id=? AND state='pending'`, string(successor.ConversationID), string(current.ConversationID)); err != nil {
		return seam.ContextRollover{}, err
	}
	successorRaw, _ := json.Marshal(successor)
	predecessorRaw, _ := json.Marshal(current)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `UPDATE conversation_context_rollovers SET phase='committed',successor_json=?,predecessor_json=?,updated_at=? WHERE command_id=? AND phase='handoff_ready'`, string(successorRaw), string(predecessorRaw), now, string(commandID)); err != nil {
		return seam.ContextRollover{}, err
	}
	var bootstrap string
	if err = tx.QueryRow(ctx, "SELECT bootstrap FROM conversation_context_rollovers WHERE command_id=?", string(commandID)).Scan(&bootstrap); err != nil {
		return seam.ContextRollover{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO conversation_context_bootstraps(successor_conversation_id,command_id,content,created_at) VALUES(?,?,?,?)`, string(successor.ConversationID), string(commandID), bootstrap, now); err != nil {
		return seam.ContextRollover{}, err
	}
	if err = bumpCatalogRevisionTx(ctx, tx); err != nil {
		return seam.ContextRollover{}, err
	}
	out, err := readContextRolloverTx(ctx, tx, commandID)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation.context_rollover.committed", "module", "conversation", "command_id", commandID,
		"predecessor_conversation_id", current.ConversationID, "successor_conversation_id", successor.ConversationID, "source_operation_id", start.SourceOperationID)
	return out, nil
}

func rolloverHeadFenceTx(ctx context.Context, tx *ledger.WriteTx, start seam.ContextRolloverStart, current seam.ConversationCoordinate) error {
	if current.HeadID == start.ExpectedHeadID && current.Generation == start.ExpectedGeneration {
		var active int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM dispatch_intents WHERE conversation_id=? AND active=1", string(current.ConversationID)).Scan(&active); err != nil {
			return err
		}
		if active != 0 {
			return catalogError(seam.CodeConversationBusy, "context_rollover_active_operation", "The predecessor still has an active operation; finish or stop it before committing rollover.")
		}
		return nil
	}
	if start.SourceOperationID != "" && current.Generation == start.ExpectedGeneration+1 {
		var conversation, state, expectedHead, actualMessage string
		var expectedGeneration int
		var active int
		err := tx.QueryRow(ctx, `SELECT d.conversation_id,d.state,d.active,d.expected_head_id,d.expected_generation,
			o.message_id FROM dispatch_intents d JOIN operations o ON o.operation_id=d.operation_id
			JOIN conversation_heads h ON h.conversation_id=o.conversation_id AND h.message_id=o.message_id
			JOIN messages m ON m.message_id=o.message_id
			WHERE d.operation_id=? AND h.head_id=? AND h.generation=? AND m.role='assistant' AND m.generation=?`,
			string(start.SourceOperationID), string(current.HeadID), current.Generation, current.Generation).Scan(&conversation, &state, &active, &expectedHead, &expectedGeneration, &actualMessage)
		if err == nil && conversation == string(current.ConversationID) && state == "completed" && active == 0 && expectedHead == string(start.ExpectedHeadID) && expectedGeneration == start.ExpectedGeneration && actualMessage != "" {
			var competing int
			if e := tx.QueryRow(ctx, "SELECT count(*) FROM dispatch_intents WHERE conversation_id=? AND active=1", string(current.ConversationID)).Scan(&competing); e != nil {
				return e
			}
			if competing == 0 {
				return nil
			}
		}
	}
	return catalogError(seam.CodeCatalogStale, "context_rollover_head_changed", "The predecessor head changed outside the named rollover source operation.")
}

func copyRolloverWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, from, to seam.OpaqueID) error {
	workspace, err := readWorkspaceTx(ctx, tx, from)
	if err != nil {
		return err
	}
	if workspace.Revision == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_workspaces(conversation_id,workspace_revision,path,updated_at) VALUES(?,?,?,?)`, string(to), workspace.Revision, workspace.Path, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func copyRolloverPresentationTx(ctx context.Context, tx *ledger.WriteTx, attachment seam.AttachmentCoordinate, to seam.OpaqueID) error {
	var revision int64
	var pinned, muted bool
	err := tx.QueryRow(ctx, `SELECT presentation_revision,pinned,muted FROM conversation_tab_presentation WHERE endpoint_id=? AND endpoint_generation=? AND conversation_id=?`, string(attachment.Endpoint.EndpointID), attachment.Endpoint.Generation, string(attachment.ConversationID)).Scan(&revision, &pinned, &muted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_tab_presentation(endpoint_id,endpoint_generation,conversation_id,presentation_revision,pinned,muted,updated_at) VALUES(?,?,?,?,?,?,?)`, string(attachment.Endpoint.EndpointID), attachment.Endpoint.Generation, string(to), revision, boolInt(pinned), boolInt(muted), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
