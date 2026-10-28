package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenEndpoint registers a host endpoint in process with the operator's
// principal (principal.go).
func (s *Store) OpenEndpoint(_ context.Context, hostID seam.OpaqueID) (seam.SurfaceEndpoint, error) {
	e := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), Generation: 1, HostID: hostID}
	if hostID == "" {
		return e, catalogError(seam.CodeAttachmentStale, "host_missing", "A host-owned endpoint identity is required.")
	}
	if s.ledger != nil {
		if _, err := s.loadModelDefault(); err != nil {
			return e, err
		}
	}
	principal, err := processPrincipal()
	if err != nil {
		return e, err
	}
	live.mu.Lock()
	e.PrincipalID = principal
	live.endpoints[e.EndpointID] = &liveEndpoint{endpoint: e}
	live.mu.Unlock()
	s.log.Info("conversation: endpoint opened", "module", "conversation",
		"endpoint_id", e.EndpointID, "host_id", hostID)
	return e, nil
}

// endpointStateTx reports whether the endpoint is closed.
func endpointStateTx(_ context.Context, e seam.SurfaceEndpoint) (bool, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	saved, ok := live.endpoints[e.EndpointID]
	return ok && saved.closed, nil
}

func requireEndpointTx(ctx context.Context, e seam.SurfaceEndpoint) error {
	closed, err := endpointStateTx(ctx, e)
	if err != nil {
		return err
	}
	if closed {
		return catalogError(seam.CodeAttachmentStale, "endpoint_closed", "The host endpoint is closed.")
	}
	return nil
}

// CloseEndpoint closes the endpoint and every open attachment it owns.
func (s *Store) CloseEndpoint(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	closed, err := endpointStateTx(ctx, endpoint)
	if err != nil {
		return err
	}
	if closed {
		return nil
	}
	live.mu.Lock()
	if saved, ok := live.endpoints[endpoint.EndpointID]; ok {
		saved.closed = true
	}
	attachments := 0
	for _, a := range live.attachments {
		if a.EndpointID == endpoint.EndpointID && !a.Closed {
			a.Closed, a.Revision = true, a.Revision+1
			attachments++
		}
	}
	live.mu.Unlock()
	s.log.Info("conversation: endpoint closed", "module", "conversation",
		"endpoint_id", endpoint.EndpointID, "host_id", endpoint.HostID, "attachments_closed", attachments)
	return nil
}
