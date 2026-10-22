package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadPolicyParkRuntime reads only durable sources qualified to the current
// executor and exact active park. StreamID comes from the message-owned
// checkpoint because a valid zero-emission stream has no frame row yet.
func (s *Store) ReadPolicyParkRuntime(ctx context.Context, operationID, parkID, streamID seam.OpaqueID) (seam.PolicyParkRuntime, error) {
	var out seam.PolicyParkRuntime
	if s == nil || s.ledger == nil || !s.policyParksEnabled || operationID == "" || parkID == "" || streamID == "" || s.currentEndpoint == nil {
		return out, journalError(seam.CodeProtocolUnqualified, "policy_park_runtime_identity", "A migrated policy park, stream identity, and current executor are required.")
	}
	q, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer q.Close()
	if err = s.requireCurrentPolicyExecutorTx(ctx, q, operationID); err != nil {
		return out, err
	}
	snapshot, err := readPolicyParkClaimSnapshot(ctx, q, operationID, parkID, *s.currentEndpoint)
	if err != nil {
		return out, err
	}
	if snapshot.parkState == "resuming" {
		return out, unsafePolicyParkClaim("policy_park_resuming", "The pending boundary may already have consumed its one-shot grant; reconcile its actual attempt before retrying.")
	}
	if err = requirePolicyExecutionEndpointTx(ctx, q, operationID, snapshot.owner.Endpoint, *s.currentEndpoint); err != nil {
		return out, err
	}
	if snapshot.continuation.Checkpoint.OperationID != operationID || snapshot.continuation.Checkpoint.PendingAttemptID != parkID {
		return out, policyParkMalformed("runtime_checkpoint_source_mismatch", nil)
	}
	revision, err := acceptedConfigRevision(snapshot.accepted.ConfigRevision)
	if err != nil {
		return out, policyParkMalformed("runtime_config_revision_invalid", err)
	}
	settings, err := readAcceptedGeneralSettings(ctx, q, revision)
	if err != nil {
		return out, err
	}
	working, err := readWorkingTurnsTx(ctx, q, string(operationID))
	if err != nil {
		return out, err
	}
	if working != nil {
		out.WorkingRevision = working.Revision
	}
	sequence, err := readPolicyParkStreamCursor(ctx, q, operationID, snapshot.continuation.Accepted.MessageID, streamID)
	if err != nil {
		return out, err
	}
	out.ConfigRevision, out.GeneralSettings, out.WorkingTurns = revision, settings, working
	out.StreamID, out.NextStreamSequence = streamID, sequence
	return out, nil
}

func acceptedConfigRevision(revision seam.ConfigRevision) (uint64, error) {
	if revision.IsZero() {
		return 0, fmt.Errorf("accepted config revision is absent")
	}
	n, err := strconv.ParseUint(revision.String(), 10, 64)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("accepted config revision is not a positive integer")
	}
	return n, nil
}

func readAcceptedGeneralSettings(ctx context.Context, q policyParkRuntimeQueryer, revision uint64) (seam.GeneralSettings, error) {
	var out seam.GeneralSettings
	var raw string
	err := q.QueryRow(ctx, `SELECT snapshot_json FROM configuration_revisions WHERE revision=?`, revision).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, policyParkMalformed("runtime_config_revision_missing", err)
	}
	if err != nil {
		return out, err
	}
	var saved config.Config
	if err = json.Unmarshal([]byte(raw), &saved); err != nil {
		return out, policyParkMalformed("runtime_config_snapshot_invalid", err)
	}
	return config.GeneralSettingsForSnapshot(saved), nil
}

type policyParkRuntimeQueryer interface {
	policyParkQueryer
	Query(context.Context, string, ...any) (*sql.Rows, error)
}
