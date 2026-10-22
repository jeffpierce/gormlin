package runartifacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CaptureRunTranscripts exports only the parent and qualified accepted
// invocations attached to the retained run. It runs from the independent
// evidence refresh loop, so transcript changes become immutable new versions.
func (s *Store) CaptureRunTranscripts(ctx context.Context, run seam.OpaqueID) error {
	if s == nil || s.ledger == nil || s.transcripts == nil || s.transcriptTargets == nil || run == "" {
		return artifactError("transcript_reader_unavailable", "The qualified transcript reader is unavailable.")
	}
	targets, err := s.transcriptTargets.ResolveRunTranscriptTargets(ctx, run)
	if err != nil {
		return err
	}
	seen := map[seam.OpaqueID]bool{}
	for _, target := range targets {
		if target.RunID != run || target.ConversationID == "" || seen[target.ConversationID] {
			continue
		}
		seen[target.ConversationID] = true
		transcript, loadErr := s.transcripts.LoadTranscript(ctx, target.ConversationID)
		if loadErr != nil {
			return loadErr
		}
		if transcript.Conversation.ConversationID != target.ConversationID || transcript.Conversation.StandingAgentID != target.StandingAgentID {
			return artifactError("transcript_identity_mismatch", "The transcript reader returned a different retained conversation identity.")
		}
		body, marshalErr := json.Marshal(struct {
			Schema     string                   `json:"schema"`
			Target     seam.RunTranscriptTarget `json:"target"`
			Head       seam.OpaqueID            `json:"head_id"`
			Generation int                      `json:"generation"`
			Transcript seam.Transcript          `json:"transcript"`
		}{"gormlin.run_artifacts.transcript.v1", target, transcript.Conversation.HeadID, transcript.Conversation.Generation, transcript})
		if marshalErr != nil {
			return marshalErr
		}
		ref, putErr := s.objects.Put(ctx, body, "application/json")
		if putErr != nil {
			return putErr
		}
		if err = s.storeTranscriptExport(ctx, target, ref, transcript); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) storeTranscriptExport(ctx context.Context, target seam.RunTranscriptTarget, ref objects.Ref, transcript seam.Transcript) error {
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var principal string
	err = read.QueryRow(ctx, `SELECT principal_id FROM dag_runs WHERE run_id=?`, string(target.RunID)).Scan(&principal)
	if closeErr := read.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	exists, err := readTranscriptDigest(ctx, s.ledger, target, principal, ref.Digest)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	name := fmt.Sprintf("transcript-%s-g%d-%s.json", shortIdentity(target.ConversationID), transcript.Conversation.Generation, shortIdentity(transcript.Conversation.HeadID))
	path, err := s.materializeObject(ctx, ref, name)
	if err != nil {
		return err
	}
	artifact, source, publication := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	w, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer w.Rollback()
	if err = s.transcriptTargets.ValidateRunTranscriptTargetTx(ctx, w, target); err != nil {
		return err
	}
	coverage := map[string]any{"conversation_id": target.ConversationID, "head_id": transcript.Conversation.HeadID, "generation": transcript.Conversation.Generation,
		"entry_count": len(transcript.Entries), "continuation_present": transcript.Continuation != nil, "operation_id": target.OperationID, "sequence": target.Sequence}
	_, err = w.Exec(ctx, `INSERT INTO run_artifact_evidence_exports(export_id,principal_id,run_id,resource_kind,resource_id,attempt_id,artifact_id,source_id,path,object_digest,object_media_type,object_size,coverage_json,exit_observed,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,0,?)`,
		string(publication), principal, string(target.RunID), "transcript", string(target.ConversationID), string(target.AttemptID), string(artifact), string(source), path, ref.Digest, ref.MediaType, ref.Size, mustJSON(coverage), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		if prior, readErr := readTranscriptDigest(ctx, s.ledger, target, principal, ref.Digest); readErr == nil && prior {
			return nil
		} else if readErr != nil {
			return readErr
		}
		return err
	}
	return w.Commit()
}

func readTranscriptDigest(ctx context.Context, db *ledger.Ledger, target seam.RunTranscriptTarget, principal, digest string) (bool, error) {
	tx, err := db.BeginRead(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Close()
	var found int
	err = tx.QueryRow(ctx, `SELECT 1 FROM run_artifact_evidence_exports WHERE principal_id=? AND run_id=? AND resource_kind='transcript' AND resource_id=? AND attempt_id=? AND object_digest=?`,
		principal, string(target.RunID), string(target.ConversationID), string(target.AttemptID), digest).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
