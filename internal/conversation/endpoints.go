package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) OpenEndpoint(ctx context.Context, hostID seam.OpaqueID) (seam.SurfaceEndpoint, error) {
	e := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), Generation: 1, HostID: hostID}
	if hostID == "" {
		return e, catalogError(seam.CodeAttachmentStale, "host_missing", "A host-owned endpoint identity is required.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return e, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT OR IGNORE INTO conversation_principals(singleton,principal_id,created_at) VALUES(1,?,?)`, string(seam.NewOpaqueID()), now)
	if err != nil {
		return e, err
	}
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&e.PrincipalID); err != nil {
		return e, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO surface_endpoints(endpoint_id,endpoint_generation,principal_id,host_id,closed,created_at) VALUES(?,?,?,?,0,?)`, string(e.EndpointID), e.Generation, string(e.PrincipalID), string(hostID), now)
	if err != nil {
		return e, err
	}
	if err = tx.Commit(); err != nil {
		return e, err
	}
	s.log.Info("conversation: endpoint opened", "module", "conversation", "receipt", true,
		"endpoint_id", e.EndpointID, "endpoint_generation", e.Generation, "host_id", hostID, "principal_id", e.PrincipalID)
	return e, nil
}

func endpointStateTx(ctx context.Context, q catalogReader, e seam.SurfaceEndpoint) (bool, error) {
	var saved seam.SurfaceEndpoint
	var closed bool
	err := q.QueryRow(ctx, `SELECT endpoint_id,endpoint_generation,principal_id,host_id,closed FROM surface_endpoints WHERE endpoint_id=?`, string(e.EndpointID)).
		Scan(&saved.EndpointID, &saved.Generation, &saved.PrincipalID, &saved.HostID, &closed)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (saved != e || e.EndpointID == "" || e.Generation <= 0)) {
		return false, catalogError(seam.CodeAttachmentStale, "endpoint_mismatch", "The host endpoint incarnation no longer matches.")
	}
	return closed, err
}

func requireEndpointTx(ctx context.Context, q catalogReader, e seam.SurfaceEndpoint) error {
	closed, err := endpointStateTx(ctx, q, e)
	if err != nil {
		return err
	}
	if closed {
		return catalogError(seam.CodeAttachmentStale, "endpoint_closed", "The host endpoint is closed.")
	}
	return nil
}

func (s *Store) CloseEndpoint(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	closed, err := endpointStateTx(ctx, tx, endpoint)
	if err != nil {
		return err
	}
	if closed {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `UPDATE conversation_attachments SET closed=1,closed_at=?,attachment_revision=attachment_revision+1
		WHERE endpoint_id=? AND endpoint_generation=? AND closed=0`, now, string(endpoint.EndpointID), endpoint.Generation)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE surface_endpoints SET closed=1,closed_at=? WHERE endpoint_id=? AND endpoint_generation=?`, now, string(endpoint.EndpointID), endpoint.Generation)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.log.Info("conversation: endpoint closed", "module", "conversation", "receipt", true,
		"endpoint_id", endpoint.EndpointID, "endpoint_generation", endpoint.Generation, "host_id", endpoint.HostID)
	return nil
}
