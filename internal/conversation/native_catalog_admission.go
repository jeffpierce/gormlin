package conversation

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// nativeCatalogStoredRefresh is one prepared native tool refresh. It lives in
// this process only; a restart drops every prepared refresh.
type nativeCatalogStoredRefresh struct {
	ref                seam.NativeCatalogRefreshRef
	conversationID     seam.OpaqueID
	attachmentID       seam.OpaqueID
	attachmentRev      int64
	endpoint           seam.SurfaceEndpoint
	expectedHeadID     seam.OpaqueID
	expectedGeneration int
	fingerprint        string
	state              string
	operationID        seam.OpaqueID
}

type liveRefresh = nativeCatalogStoredRefresh

func (s *Store) consumeNativeCatalogRefreshTx(ctx context.Context, _ *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted) error {
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return nil
	}
	if accepted.NativeCatalogRefresh == nil {
		if _, err := loadNativeCatalogRefreshByConversationTx(ctx, nil, cmd.ConversationID); err == nil {
			return nativeCatalogStale("refresh_reference_missing", "A prepared native catalog refresh must be explicitly attached to this send.")
		}
		return nil
	}
	ref := *accepted.NativeCatalogRefresh
	if err := validateAcceptedNativeCatalogSnapshot(accepted, ref.Snapshot); err != nil {
		return err
	}
	revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if err != nil || revision == 0 || revision != ref.Snapshot.ConfigRevision {
		return nativeCatalogStale("refresh_config_changed", "The prepared native catalog refresh configuration changed before dispatch.")
	}
	query := nativeCatalogQueryForCommand(cmd, ref.Snapshot)
	candidate, err := qualifyNativeCatalogTx(ctx, nil, query, ref.Snapshot)
	if err != nil {
		return err
	}
	if err := validateNativeCatalogRefreshRef(ref, candidate, cmd, ref.Snapshot); err != nil {
		return err
	}
	stored, err := loadNativeCatalogRefreshByCommandTx(ctx, nil, ref.CommandID)
	if err != nil {
		return err
	}
	if !sameNativeCatalogRefreshRef(stored.ref, ref) {
		return nativeCatalogStale("refresh_reference_changed", "The prepared refresh no longer matches its accepted reference.")
	}
	if stored.state != "pending" {
		return nativeCatalogStale("refresh_not_pending", "The prepared native catalog refresh is no longer pending.")
	}
	if err := validateStoredNativeCatalogRefresh(stored, candidate, cmd); err != nil {
		return err
	}
	if err := validateNativeCatalogRefreshPrincipalTx(ctx, nil, stored, cmd.Origin.Endpoint); err != nil {
		return err
	}
	if !finishNativeCatalogRefresh(ref.CommandID, "consumed", accepted.OperationID) {
		return nativeCatalogStale("refresh_race", "The prepared native catalog refresh changed before dispatch.")
	}
	s.log.Info("conversation.native_catalog.refresh_consumed", "module", "conversation", "command_id", ref.CommandID,
		"operation_id", accepted.OperationID, "conversation_id", cmd.ConversationID, "at", time.Now().UTC())
	return nil
}

// finishNativeCatalogRefresh moves a pending refresh to a terminal state.
func finishNativeCatalogRefresh(commandID seam.OpaqueID, state string, operationID seam.OpaqueID) bool {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, r := range live.refreshes {
		if r.ref.CommandID == commandID && r.state == "pending" {
			r.state, r.operationID = state, operationID
			return true
		}
	}
	return false
}

// loadNativeCatalogRefreshByCommandTx returns sql.ErrNoRows when none exists.
func loadNativeCatalogRefreshByCommandTx(_ context.Context, _ catalogReader, commandID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, r := range live.refreshes {
		if r.ref.CommandID == commandID {
			return *r, nil
		}
	}
	return nativeCatalogStoredRefresh{}, sql.ErrNoRows
}

// loadNativeCatalogRefreshByConversationTx returns the newest pending refresh.
func loadNativeCatalogRefreshByConversationTx(_ context.Context, _ catalogReader, conversationID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for i := len(live.refreshes) - 1; i >= 0; i-- {
		if r := live.refreshes[i]; r.conversationID == conversationID && r.state == "pending" {
			return *r, nil
		}
	}
	return nativeCatalogStoredRefresh{}, sql.ErrNoRows
}

func validateStoredNativeCatalogRefresh(stored nativeCatalogStoredRefresh, candidate nativeCatalogCandidate, cmd seam.SendCommand) error {
	if stored.conversationID != cmd.ConversationID || stored.attachmentID != cmd.Origin.AttachmentID ||
		stored.attachmentRev != cmd.Origin.AttachmentRevision || stored.endpoint.EndpointID != cmd.Origin.Endpoint.EndpointID || stored.endpoint.Generation != cmd.Origin.Endpoint.Generation ||
		stored.expectedHeadID != cmd.ConversationHeadID || stored.expectedGeneration != cmd.ExpectedConversationGeneration ||
		stored.fingerprint != candidate.fingerprint {
		return nativeCatalogStale("refresh_coordinates", "The prepared native catalog refresh no longer matches this send.")
	}
	return nil
}

func validateNativeCatalogRefreshPrincipalTx(_ context.Context, _ catalogReader, stored nativeCatalogStoredRefresh, endpoint seam.SurfaceEndpoint) error {
	live.mu.Lock()
	saved, ok := live.endpoints[stored.endpoint.EndpointID]
	live.mu.Unlock()
	if !ok || saved.endpoint.Generation != stored.endpoint.Generation {
		return catalogError(seam.CodeAttachmentStale, "refresh_endpoint_missing", "The native catalog refresh endpoint no longer exists.")
	}
	if saved.endpoint.PrincipalID == "" || saved.endpoint.PrincipalID != endpoint.PrincipalID {
		return catalogError(seam.CodeAttachmentStale, "refresh_principal", "The native catalog refresh belongs to another principal.")
	}
	return nil
}

func validateAcceptedNativeCatalogSnapshot(accepted seam.Accepted, snapshot seam.NativeCatalogSnapshot) error {
	if accepted.SelectedBinding != snapshot.Binding || accepted.ProviderSnapshot == nil || accepted.ProviderSnapshot.NativeHome != snapshot.NativeHome ||
		!sameNativeCatalogAcceptedRoute(accepted.SelectedRouteModel, snapshot.RouteModel) {
		return nativeCatalogStale("accepted_snapshot_changed", "The accepted native catalog snapshot changed before dispatch.")
	}
	return nil
}

func sameNativeCatalogAcceptedRoute(accepted *seam.RouteModelCoordinate, snapshot seam.RouteModelCoordinate) bool {
	if accepted == nil {
		return snapshot == (seam.RouteModelCoordinate{})
	}
	return accepted.ProvenanceValid() && snapshot.ProvenanceValid() &&
		sameNativeCatalogRouteCoordinate(*accepted, snapshot)
}
