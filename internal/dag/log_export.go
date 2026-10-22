package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxLogExportBytes = 8 << 20

type logExportDocument struct {
	SchemaVersion    string                      `json:"schema_version"`
	RunID            seam.OpaqueID               `json:"run_id"`
	RunRevision      int64                       `json:"run_revision"`
	State            string                      `json:"state"`
	Parent           seam.ConversationCoordinate `json:"parent"`
	DefinitionDigest string                      `json:"definition_digest"`
	CapturedAt       time.Time                   `json:"captured_at"`
	FirstSequence    int64                       `json:"first_sequence"`
	LastSequence     int64                       `json:"last_sequence"`
	EntryCount       int                         `json:"entry_count"`
	PrunedThrough    int64                       `json:"pruned_through"`
	Entries          []logExportEntry            `json:"entries"`
}

type logExportEntry struct {
	Sequence    int64         `json:"sequence"`
	TaskID      seam.OpaqueID `json:"task_id,omitempty"`
	AttemptID   seam.OpaqueID `json:"attempt_id,omitempty"`
	OperationID seam.OpaqueID `json:"operation_id,omitempty"`
	CommandID   seam.OpaqueID `json:"command_id,omitempty"`
	ReceiptID   seam.OpaqueID `json:"receipt_id,omitempty"`
	Event       string        `json:"event"`
	Reason      string        `json:"reason,omitempty"`
	Outcome     seam.Outcome  `json:"outcome,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
}

func exportDigest(command seam.DAGLogExportCommand) string {
	d, _, _ := digest(struct {
		CommandID seam.OpaqueID `json:"command_id"`
		RunID     seam.OpaqueID `json:"run_id"`
		Revision  int64         `json:"expected_run_revision"`
	}{command.CommandID, command.RunID, command.ExpectedRunRevision})
	return d
}

func (s *Store) ExportDAGLog(ctx context.Context, command seam.DAGLogExportCommand) (out seam.DAGLogExportReceipt, err error) {
	started := time.Now()
	stage := "validate"
	defer func() {
		if err != nil {
			s.log.Warn("DAG transition-log export refused", "module", "conversation", "component", "dag", "receipt", true, "command_id", command.CommandID, "run_id", command.RunID, "run_revision", command.ExpectedRunRevision, "phase", stage, "cause", logExportCause(err), "duration_ms", time.Since(started).Milliseconds())
		}
	}()
	if command.CommandID == "" || command.RunID == "" || command.ExpectedRunRevision < 1 {
		return out, invalid("log_export_shape", "Transition-log export requires a command, run, and positive run revision.")
	}
	if s.objects == nil {
		return out, typed(seam.CodeRouteUnavailable, seam.PhaseValidation, "log_export_objects_unavailable", "Transition-log export storage is unavailable.")
	}
	d := exportDigest(command)
	stage = "qualify"
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	if err = s.conversations.ValidateEndpointReadTx(ctx, tx, command.Endpoint); err != nil {
		_ = tx.Close()
		return out, err
	}
	var principal string
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM surface_endpoints WHERE endpoint_id=?", string(command.Endpoint.EndpointID)).Scan(&principal); err != nil {
		_ = tx.Close()
		return out, err
	}
	if principal != string(command.Endpoint.PrincipalID) {
		_ = tx.Close()
		return out, invalid("principal_scope", "Transition-log export endpoint principal does not match.")
	}
	if owner, ownerErr := s.runPrincipal(ctx, tx, command.RunID); ownerErr != nil {
		_ = tx.Close()
		return out, ownerErr
	} else if owner != principal {
		_ = tx.Close()
		return out, invalid("principal_scope", "The selected DAG run belongs to another principal.")
	}
	if existing, found, replayErr := s.readExportCommand(ctx, tx, command, d); replayErr != nil || found {
		_ = tx.Close()
		if replayErr != nil {
			return out, replayErr
		}
		stage = "replay_verify"
		if err = s.verifyExportReceipt(ctx, existing); err != nil {
			return out, err
		}
		existing.Replayed = true
		return existing, nil
	}
	stage = "capture"
	doc, err := s.captureLogDocument(ctx, tx, principal, command)
	if err != nil {
		_ = tx.Close()
		return out, err
	}
	if err = tx.Close(); err != nil {
		return out, err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return out, err
	}
	if len(raw) > maxLogExportBytes {
		return out, invalid("log_export_bound", "The retained transition log exceeds the export size bound.")
	}
	stage = "publish"
	ref, err := s.objects.Put(ctx, raw, "application/json")
	if err != nil {
		return out, typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_publish", "The transition log could not be published.")
	}
	path, err := s.objects.Path(ref)
	if err != nil {
		return out, typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_path", "The published transition log location is unavailable.")
	}
	if err = s.verifyExportObject(ctx, ref, raw); err != nil {
		return out, err
	}
	stage = "commit"
	txw, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer txw.Rollback()
	if err = s.conversations.ValidateEndpointTx(ctx, txw, command.Endpoint); err != nil {
		return out, err
	}
	var owner string
	if err = txw.QueryRow(ctx, "SELECT principal_id FROM dag_runs WHERE run_id=?", string(command.RunID)).Scan(&owner); err != nil {
		return out, err
	}
	if owner != string(command.Endpoint.PrincipalID) {
		return out, invalid("principal_scope", "The selected DAG run belongs to another principal.")
	}
	if existing, found, replayErr := s.readExportCommand(ctx, txw, command, d); replayErr != nil || found {
		if replayErr != nil {
			return out, replayErr
		}
		_ = txw.Rollback()
		stage = "replay_verify"
		if err = s.verifyExportReceipt(ctx, existing); err != nil {
			return out, err
		}
		existing.Replayed = true
		return existing, nil
	}
	receiptID := seam.NewOpaqueID()
	created := time.Now().UTC()
	out = seam.DAGLogExportReceipt{SchemaVersion: seam.DAGLogExportedSchema, CommandID: command.CommandID, ReceiptID: receiptID, PrincipalID: command.Endpoint.PrincipalID, RunID: command.RunID, RunRevision: doc.RunRevision, CreatedAt: created, FirstSequence: doc.FirstSequence, LastSequence: doc.LastSequence, EntryCount: doc.EntryCount, PrunedThrough: doc.PrunedThrough, Digest: ref.Digest, Size: ref.Size, MediaType: ref.MediaType, URI: s.objects.URI(ref), Path: path}
	_, err = txw.Exec(ctx, `INSERT INTO dag_log_exports(command_id,principal_id,run_id,command_digest,receipt_id,run_revision,created_at,first_sequence,last_sequence,entry_count,pruned_through,digest,size,media_type,uri,path) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(command.CommandID), string(command.Endpoint.PrincipalID), string(command.RunID), d, string(receiptID), out.RunRevision, created.Format(time.RFC3339Nano), out.FirstSequence, out.LastSequence, out.EntryCount, out.PrunedThrough, out.Digest, out.Size, out.MediaType, out.URI, out.Path)
	if err != nil {
		_ = txw.Rollback()
		if replay, found, replayErr := s.replayExportAfterRace(ctx, command, d); replayErr == nil && found {
			return replay, nil
		}
		return out, err
	}
	if err = txw.Commit(); err != nil {
		return out, err
	}
	s.log.Info("DAG transition-log export published", "module", "conversation", "component", "dag", "receipt", true, "command_id", out.CommandID, "run_id", out.RunID, "run_revision", out.RunRevision, "receipt_id", out.ReceiptID, "digest", out.Digest, "entry_count", out.EntryCount, "first_sequence", out.FirstSequence, "last_sequence", out.LastSequence, "pruned_through", out.PrunedThrough, "duration_ms", time.Since(started).Milliseconds())
	return out, nil
}

func (s *Store) captureLogDocument(ctx context.Context, q queryer, principal string, command seam.DAGLogExportCommand) (logExportDocument, error) {
	var out logExportDocument
	var parentConversation, parentAgent, parentHead string
	if err := q.QueryRow(ctx, `SELECT r.run_id,r.state,r.revision,r.parent_conversation_id,r.parent_standing_agent_id,r.parent_head_id,r.parent_generation,r.definition_digest FROM dag_runs r WHERE r.run_id=? AND r.principal_id=?`, string(command.RunID), principal).Scan(&out.RunID, &out.State, &out.RunRevision, &parentConversation, &parentAgent, &parentHead, &out.Parent.Generation, &out.DefinitionDigest); err != nil {
		return out, err
	}
	if out.RunRevision != command.ExpectedRunRevision {
		return out, typed(seam.CodeGenerationStale, seam.PhaseValidation, "log_export_stale", "The selected DAG run changed; refresh before exporting its transition log.")
	}
	out.Parent.ConversationID, out.Parent.StandingAgentID, out.Parent.HeadID = seam.OpaqueID(parentConversation), seam.OpaqueID(parentAgent), seam.OpaqueID(parentHead)
	out.CapturedAt = time.Now().UTC()
	var err error
	rows, err := q.Query(ctx, `SELECT l.sequence,l.task_id,l.attempt_id,COALESCE(a.operation_id,''),COALESCE(a.attempt_id,''),l.event,l.reason,l.created_at,l.command_id,l.receipt_id,l.outcome FROM dag_logs l LEFT JOIN dag_attempts a ON a.attempt_id=l.attempt_id AND a.run_id=l.run_id AND (l.task_id='' OR a.task_id=l.task_id) WHERE l.run_id=? ORDER BY l.sequence ASC LIMIT ?`, string(command.RunID), maxLogs+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.SchemaVersion = "gormlin.dag.log.document.v1"
	out.Entries = []logExportEntry{}
	for rows.Next() {
		if len(out.Entries) >= maxLogs {
			return out, invalid("log_export_bound", "The retained transition log exceeds the entry bound.")
		}
		var e logExportEntry
		var task, attempt, operation, joinedAttempt, event, reason, at, commandID, receiptID string
		if err = rows.Scan(&e.Sequence, &task, &attempt, &operation, &joinedAttempt, &event, &reason, &at, &commandID, &receiptID, &e.Outcome); err != nil {
			return out, err
		}
		if e.Sequence < 1 || (attempt != "" && joinedAttempt != attempt) {
			s.log.Warn("DAG log export provenance refused", "module", "conversation", "component", "dag", "receipt", true, "command_id", command.CommandID, "run_id", command.RunID, "sequence", e.Sequence, "task_id", task, "attempt_id", attempt, "matched_attempt_id", joinedAttempt)
			return out, invalid("log_export_provenance", "A retained transition has invalid sequence or attempt provenance.")
		}
		e.TaskID, e.AttemptID, e.OperationID, e.CommandID, e.ReceiptID = seam.OpaqueID(task), seam.OpaqueID(attempt), seam.OpaqueID(operation), seam.OpaqueID(commandID), seam.OpaqueID(receiptID)
		e.Event, e.Reason, e.CreatedAt = event, reason, time.Time{}
		if e.CreatedAt, err = parseDAGTime(at); err != nil {
			return out, err
		}
		if len(out.Entries) > 0 && e.Sequence != out.Entries[len(out.Entries)-1].Sequence+1 {
			return out, invalid("log_export_gap", "The retained transition log has an unexplained sequence gap.")
		}
		out.Entries = append(out.Entries, e)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	out.EntryCount = len(out.Entries)
	if out.EntryCount > 0 {
		out.FirstSequence, out.LastSequence = out.Entries[0].Sequence, out.Entries[len(out.Entries)-1].Sequence
		out.PrunedThrough = out.FirstSequence - 1
	}
	return out, nil
}

func (s *Store) verifyExportObject(ctx context.Context, ref objects.Ref, expected []byte) error {
	data, err := s.objects.Read(ctx, ref)
	if err != nil {
		var objectErr *objects.Error
		if errors.As(err, &objectErr) && objectErr.Code == objects.CodeMissing {
			return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_missing", "The published transition log is unavailable.")
		}
		if errors.As(err, &objectErr) && objectErr.Code == objects.CodeCorrupt {
			return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_corrupt", "The published transition log failed immutable verification.")
		}
		return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_read", "The published transition log could not be verified.")
	}
	if int64(len(data)) != ref.Size || rawDigest(data) != ref.Digest || (expected != nil && string(data) != string(expected)) {
		return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_changed", "The published transition log failed immutable verification.")
	}
	return nil
}

func (s *Store) readExportCommand(ctx context.Context, q queryer, command seam.DAGLogExportCommand, digest string) (seam.DAGLogExportReceipt, bool, error) {
	var out seam.DAGLogExportReceipt
	var principal, run, savedDigest, receipt, created string
	err := q.QueryRow(ctx, `SELECT principal_id,run_id,command_digest,receipt_id,run_revision,created_at,first_sequence,last_sequence,entry_count,pruned_through,digest,size,media_type,uri,path FROM dag_log_exports WHERE principal_id=? AND command_id=?`, string(command.Endpoint.PrincipalID), string(command.CommandID)).Scan(&principal, &run, &savedDigest, &receipt, &out.RunRevision, &created, &out.FirstSequence, &out.LastSequence, &out.EntryCount, &out.PrunedThrough, &out.Digest, &out.Size, &out.MediaType, &out.URI, &out.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if savedDigest != digest || run != string(command.RunID) {
		return out, true, conflict("log_export_command_changed", "The export command identity already names a different request.")
	}
	out.SchemaVersion, out.CommandID, out.ReceiptID, out.PrincipalID, out.RunID = seam.DAGLogExportedSchema, command.CommandID, seam.OpaqueID(receipt), command.Endpoint.PrincipalID, command.RunID
	out.CreatedAt, err = parseDAGTime(created)
	if err != nil {
		return out, true, err
	}
	return out, true, nil
}
