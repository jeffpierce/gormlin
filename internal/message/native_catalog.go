package message

import (
	"context"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (a *Authority) nativeCatalogStore() (seam.NativeCatalogStore, error) {
	s, ok := a.store.(seam.NativeCatalogStore)
	if !ok {
		return nil, nativeCatalogError("Native tool refresh is unavailable.")
	}
	return s, nil
}

func nativeCatalogError(message string) error {
	return seam.TypedError{Code: seam.CodeNativeCatalogUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationUserAction, Message: message}
}

// Metadata comes from the already activated runtime. Inspect and prepare do
// not call the provider or change its native session.
func (a *Authority) nativeCatalogSnapshot(ctx context.Context, bindingID seam.OpaqueID) (seam.NativeCatalogSnapshot, error) {
	if a.runtime == nil {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("Enable a native provider before refreshing its tools.")
	}
	revision, err := a.acceptanceRevision(ctx)
	if err != nil {
		return seam.NativeCatalogSnapshot{}, err
	}
	numeric, err := strconv.ParseUint(revision.String(), 10, 63)
	if err != nil || numeric == 0 {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("Reload provider settings and try the tool refresh again.")
	}
	lease, err := a.runtime.Acquire(ctx, numeric, bindingID, seam.ExecutionModeNativeAgent)
	if err != nil {
		return seam.NativeCatalogSnapshot{}, err
	}
	defer lease.Release(context.Background())
	snap := lease.Snapshot()
	if snap.NativeHome.IsZero() || snap.NativeHome.Validate() != nil {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("Check that the selected native account and its saved home are available before refreshing tools.")
	}
	definitions := copiedHostDefinitions(a.toolRegistry)
	fingerprint, err := hostCatalogFingerprint(definitions)
	if err != nil {
		return seam.NativeCatalogSnapshot{}, err
	}
	return seam.NativeCatalogSnapshot{ConfigRevision: numeric, Binding: snap.Binding, NativeHome: snap.NativeHome, Tools: fingerprint}, nil
}

func (a *Authority) InspectNativeCatalog(ctx context.Context, q seam.NativeCatalogQuery) (seam.NativeCatalogOffer, error) {
	store, err := a.nativeCatalogStore()
	if err != nil {
		return seam.NativeCatalogOffer{}, err
	}
	snapshot, snapshotErr := a.nativeCatalogSnapshotForQuery(ctx, q)
	// Store still reports any pending intent when runtime metadata is unavailable.
	offer, err := store.InspectNativeCatalog(ctx, q, snapshot)
	if err == nil && snapshotErr != nil {
		offer.Available = false
		offer.Reason = nativeCatalogSnapshotReason(snapshotErr)
	}
	return offer, err
}

func nativeCatalogSnapshotReason(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Message != "" {
		return typed.Message
	}
	return "The selected native provider is unavailable. Check provider settings before preparing a refresh."
}

func (a *Authority) RefreshNativeCatalog(ctx context.Context, cmd seam.NativeCatalogCommand) (seam.ConversationMutation, error) {
	store, err := a.nativeCatalogStore()
	if err != nil {
		return seam.ConversationMutation{}, err
	}
	prior, err := store.LoadNativeCatalogAction(ctx, cmd)
	if err != nil {
		return seam.ConversationMutation{}, err
	}
	if prior != nil {
		return *prior, nil
	}
	if !a.reserveRecovery(cmd.ConversationID) {
		return seam.ConversationMutation{}, conversationBusyError("A message or conversation mutation is active; wait for it to finish.")
	}
	defer a.releaseRecovery(cmd.ConversationID)
	var snapshot seam.NativeCatalogSnapshot
	if cmd.Action == "prepare" {
		snapshot, err = a.nativeCatalogSnapshotForQuery(ctx, cmd.NativeCatalogQuery)
		if err != nil {
			return seam.ConversationMutation{}, nativeCatalogError("The exact native provider settings are unavailable. Check status before preparing a refresh.")
		}
	}
	result, err := store.RefreshNativeCatalog(ctx, cmd, snapshot)
	if err == nil {
		a.log.Info("message: native tool refresh action", "module", "message", "command_id", cmd.CommandID, "action", cmd.Action, "conversation_id", cmd.ConversationID, "receipt_id", result.ReceiptID, "provider_effect", false)
	}
	return result, err
}

func (a *Authority) acceptedNativeRefresh(ctx context.Context, job *dispatchJob, accepted seam.Accepted) (*seam.NativeCatalogRefreshRef, error) {
	if job.cmd.Origin == nil || job.cmd.Origin.Kind != "local-gui" {
		return nil, nil
	}
	store, ok := a.store.(seam.NativeCatalogStore)
	if !ok {
		return nil, nil
	}
	revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 63)
	if err != nil {
		return nil, err
	}
	defs := job.hostDefinitions
	if !job.admitted.Allows("*", "*") {
		// Qualify the candidate catalog for a pending refresh. The tool
		// dispatcher will still recheck live authority on every call.
		authority, _ := a.standingAgents.(seam.StandingAgentAuthorityReader)
		probe := tools.WithOrigin(ctx, tools.Origin{Kind: job.cmd.Origin.Kind})
		probe = tools.WithExecutionContext(probe, tools.ExecutionContext{
			StandingAgentAuthority: authority, StandingAgentID: accepted.StandingAgentID, OperationID: accepted.OperationID,
			AcceptedOrigin: job.cmd.Origin, IsDelegatedConversation: a.delegatedConversationReader(accepted.ConversationID),
		})
		if tools.HasGrantedPrimaryAuthority(probe) {
			defs = copiedHostDefinitions(a.toolRegistry)
		}
	}
	fingerprint, err := hostCatalogFingerprint(defs)
	if err != nil {
		return nil, err
	}
	snapshot := seam.NativeCatalogSnapshot{ConfigRevision: revision, Binding: job.binding, NativeHome: job.provider.nativeHome, Tools: fingerprint}
	if job.routeModel != nil {
		snapshot.RouteModel = *job.routeModel
	}
	ref, err := store.LoadNativeCatalogRefresh(ctx, job.cmd, accepted, snapshot)
	if ref != nil {
		if _, ok := a.journal.(seam.NativeCatalogStore); !ok {
			return nil, nativeCatalogError("Gormlin cannot save the native tool refresh for this message.")
		}
	}
	return ref, err
}
