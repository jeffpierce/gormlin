package dag

import (
	"context"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func existingRef(r seam.DAGLogExportReceipt) objects.Ref {
	return objects.Ref{Digest: r.Digest, MediaType: r.MediaType, Size: r.Size}
}

func (s *Store) runPrincipal(ctx context.Context, q queryer, runID seam.OpaqueID) (string, error) {
	var principal string
	err := q.QueryRow(ctx, "SELECT principal_id FROM dag_runs WHERE run_id=?", string(runID)).Scan(&principal)
	return principal, err
}

func (s *Store) replayExportAfterRace(ctx context.Context, command seam.DAGLogExportCommand, digest string) (seam.DAGLogExportReceipt, bool, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.DAGLogExportReceipt{}, false, err
	}
	if err = s.conversations.ValidateEndpointReadTx(ctx, tx, command.Endpoint); err != nil {
		_ = tx.Close()
		return seam.DAGLogExportReceipt{}, false, err
	}
	owner, err := s.runPrincipal(ctx, tx, command.RunID)
	if err != nil || owner != string(command.Endpoint.PrincipalID) {
		_ = tx.Close()
		if err != nil {
			return seam.DAGLogExportReceipt{}, false, err
		}
		return seam.DAGLogExportReceipt{}, false, invalid("principal_scope", "The selected DAG run belongs to another principal.")
	}
	receipt, found, err := s.readExportCommand(ctx, tx, command, digest)
	if closeErr := tx.Close(); err == nil {
		err = closeErr
	}
	if err != nil || !found {
		return receipt, found, err
	}
	if err = s.verifyExportReceipt(ctx, receipt); err != nil {
		return seam.DAGLogExportReceipt{}, false, err
	}
	receipt.Replayed = true
	return receipt, true, nil
}

func logExportCause(err error) string {
	var e seam.TypedError
	if errors.As(err, &e) && strings.HasPrefix(e.UnderlyingCause.Type, "log_export_") {
		return e.UnderlyingCause.Type
	}
	return diagnosticCause(err)
}

func (s *Store) verifyExportReceipt(ctx context.Context, receipt seam.DAGLogExportReceipt) error {
	ref := existingRef(receipt)
	path, err := s.objects.Path(ref)
	if err != nil || path != receipt.Path || s.objects.URI(ref) != receipt.URI {
		return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_location_changed", "The retained transition log location does not match this host's object store.")
	}
	return s.verifyExportObject(ctx, ref, nil)
}
