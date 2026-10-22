package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type contextRolloverAttachment struct {
	Endpoint           seam.SurfaceEndpoint `json:"endpoint"`
	AttachmentID       seam.OpaqueID        `json:"attachment_id"`
	AttachmentRevision int64                `json:"attachment_revision"`
	ConversationID     seam.OpaqueID        `json:"conversation_id"`
}

func readContextRolloverTx(ctx context.Context, q catalogReader, id seam.OpaqueID) (seam.ContextRollover, error) {
	var out seam.ContextRollover
	var attachmentRaw, predecessorRaw, successorRaw, scopeRaw, writerRaw string
	var createdRaw, updatedRaw string
	var bootstrap sql.NullString
	err := q.QueryRow(ctx, `SELECT command_id,phase,cause,trigger,source_digest,source_operation_id,prepared_session,prepared_handoff,profile,writer_json,attachment_json,predecessor_json,COALESCE(successor_json,''),scope_json,session_memory_ref,handoff_memory_ref,bootstrap,created_at,updated_at
	 FROM conversation_context_rollovers WHERE command_id=?`, string(id)).Scan(&out.CommandID, &out.Phase, &out.Cause, &out.Trigger, &out.SourceDigest, &out.SourceOperationID,
		&out.PreparedSession, &out.PreparedHandoff, &out.Profile, &writerRaw, &attachmentRaw, &predecessorRaw, &successorRaw, &scopeRaw, &out.SessionMemoryRef, &out.HandoffMemoryRef, &bootstrap, &createdRaw, &updatedRaw)
	if err != nil {
		return out, err
	}
	if out.CreatedAt, err = time.Parse(time.RFC3339Nano, createdRaw); err != nil {
		return out, err
	}
	if out.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedRaw); err != nil {
		return out, err
	}
	var attachment contextRolloverAttachment
	if err = json.Unmarshal([]byte(attachmentRaw), &attachment); err != nil {
		return out, err
	}
	if err = json.Unmarshal([]byte(writerRaw), &out.Writer); err != nil {
		return out, err
	}
	out.Endpoint, out.AttachmentID, out.AttachmentRevision = attachment.Endpoint, attachment.AttachmentID, attachment.AttachmentRevision
	if err = json.Unmarshal([]byte(predecessorRaw), &out.Predecessor); err != nil {
		return out, err
	}
	if successorRaw != "" {
		var successor seam.ConversationCoordinate
		if err = json.Unmarshal([]byte(successorRaw), &successor); err != nil {
			return out, err
		}
		out.Successor = &successor
	}
	if scopeRaw != "null" && scopeRaw != "" {
		out.Scope = &seam.PalaceBootstrapScope{}
		if err = json.Unmarshal([]byte(scopeRaw), out.Scope); err != nil {
			return out, err
		}
	}
	if bootstrap.Valid {
		out.Bootstrap = bootstrap.String
	}
	return out, nil
}

func (s *Store) ReadContextSuccessor(ctx context.Context, predecessorID seam.OpaqueID) (seam.ContextRollover, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ContextRollover{}, err
	}
	defer tx.Close()
	var command string
	err = tx.QueryRow(ctx, "SELECT command_id FROM conversation_context_rollovers WHERE predecessor_conversation_id=?", string(predecessorID)).Scan(&command)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.ContextRollover{}, nil
	}
	if err != nil {
		return seam.ContextRollover{}, err
	}
	return readContextRolloverTx(ctx, tx, seam.OpaqueID(command))
}

func (s *Store) ReadContextBootstrap(ctx context.Context, successorID seam.OpaqueID) (string, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Close()
	var content string
	err = tx.QueryRow(ctx, "SELECT content FROM conversation_context_bootstraps WHERE successor_conversation_id=?", string(successorID)).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return content, err
}

func (s *Store) ListPendingContextRollovers(ctx context.Context) ([]seam.ContextRollover, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, "SELECT command_id FROM conversation_context_rollovers WHERE phase IN ('started','handoff_ready') ORDER BY created_at,command_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []seam.ContextRollover
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		item, e := readContextRolloverTx(ctx, tx, seam.OpaqueID(id))
		if e != nil {
			return nil, e
		}
		out = append(out, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []seam.ContextRollover{}
	}
	return out, nil
}
