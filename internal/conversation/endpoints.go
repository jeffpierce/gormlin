package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenEndpoint registers a host endpoint in process. The local principal is
// created by the first endpoint of this process and shared by later ones.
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
	live.mu.Lock()
	if live.principal == "" {
		live.principal = seam.NewOpaqueID()
	}
	e.PrincipalID = live.principal
	live.endpoints[e.EndpointID] = &liveEndpoint{endpoint: e}
	live.mu.Unlock()
	s.log.Info("conversation: endpoint opened", "module", "conversation",
		"endpoint_id", e.EndpointID, "endpoint_generation", e.Generation, "host_id", hostID, "principal_id", e.PrincipalID)
	return e, nil
}

// endpointStateTx reports whether the exact endpoint incarnation is closed. An
// unknown or changed incarnation is stale.
func endpointStateTx(_ context.Context, _ catalogReader, e seam.SurfaceEndpoint) (bool, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	saved, ok := live.endpoints[e.EndpointID]
	if !ok || saved.endpoint != e || e.EndpointID == "" || e.Generation <= 0 {
		return false, catalogError(seam.CodeAttachmentStale, "endpoint_mismatch", "The host endpoint incarnation no longer matches.")
	}
	return saved.closed, nil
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

// CloseEndpoint closes the endpoint and every open attachment it owns.
func (s *Store) CloseEndpoint(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	closed, err := endpointStateTx(ctx, nil, endpoint)
	if err != nil {
		return err
	}
	if closed {
		return nil
	}
	live.mu.Lock()
	live.endpoints[endpoint.EndpointID].closed = true
	attachments := 0
	for _, a := range live.attachments {
		if a.EndpointID == endpoint.EndpointID && a.EndpointGeneration == endpoint.Generation && !a.Closed {
			a.Closed, a.Revision = true, a.Revision+1
			attachments++
		}
	}
	live.mu.Unlock()
	s.log.Info("conversation: endpoint closed", "module", "conversation",
		"endpoint_id", endpoint.EndpointID, "endpoint_generation", endpoint.Generation, "host_id", endpoint.HostID, "attachments_closed", attachments)
	return nil
}
