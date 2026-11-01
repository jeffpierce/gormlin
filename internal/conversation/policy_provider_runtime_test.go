package conversation

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A held turn resumed on a provider leased from settings the operator edited
// while it was held continues under those settings; it is refused only when
// the new lease would charge a different account than the one the turn was
// accepted on. On bf84e719 the qualifier the message host calls let any lease
// through (the account check needed the superseded settings revision, which
// is no longer kept), so the operator could be billed on the wrong account.
func TestResumedHeldTurnKeepsItsAccountAcrossASettingsChange(t *testing.T) {
	ctx, log := context.Background(), slog.New(slog.DiscardHandler)
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, log)
	if err = store.EnableTranscriptFiles(filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
	store.EnablePolicyParks()
	store.SetCurrentEndpoint(seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()})
	operation, park := seam.NewOpaqueID(), seam.NewOpaqueID()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES",
		RouteGeneration: 4, VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}
	payer := seam.UsageBindingMetadata{VendorID: "anthropic", AccountLabel: "Personal", BillingLaneID: "payer", IntendedClass: "api-metered", ConfiguredAuthSource: "api-key"}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: operation, ConfigRevision: seam.ConfigRevisionInt(3)},
		State: seam.AcceptanceAccepted, SelectedBinding: binding, ProviderSnapshot: &seam.AcceptedProviderSnapshot{
			CredentialReferenceID: "credential", CredentialGeneration: 2, EffectiveAuthClass: seam.AuthClassAPIKey, Metadata: payer}}
	view := seam.UsageAttemptView{Outcome: "held", Reason: "request_limit",
		Attribution: seam.UsageAttribution{AttemptID: park, OperationID: operation, ConversationID: seam.NewOpaqueID(), AdmittedAt: time.Now().UTC()}}
	if err = store.CreatePolicyPark(ctx, view, seam.PolicyParkPreparation{}); err != nil {
		t.Fatal(err)
	}
	if err = store.AttachPolicyParkSource(park, seam.SendCommand{}, accepted); err != nil {
		t.Fatal(err)
	}

	// Settings changed while the turn was held: the live revision moved on, the
	// route generation, credential generation and account label changed.
	auth := string(seam.AuthClassAPIKey)
	renewed := binding
	renewed.RouteGeneration = 5
	relabelled := payer
	relabelled.AccountLabel = "Home"
	lease := seam.UsageAttribution{OperationID: operation, SelectedBinding: renewed, Metadata: relabelled, CredentialReferenceID: "credential",
		CredentialGeneration: 3, EffectiveAuthSource: &auth, ConfigRevision: accepted.ConfigRevision}
	if err = store.QualifyPolicyProviderRuntime(ctx, lease, seam.ConfigRevisionInt(9), seam.NativeHomeAffinity{}); err != nil {
		t.Fatalf("resume after a settings change was refused: %v", err)
	}

	// The binding now points at another account: resuming would bill it.
	elsewhere := lease
	elsewhere.SelectedBinding.AccountID = "other-account"
	err = store.QualifyPolicyProviderRuntime(ctx, elsewhere, seam.ConfigRevisionInt(9), seam.NativeHomeAffinity{})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "policy_provider_continuation_account_changed" {
		t.Fatalf("resume onto a different account was not refused with its cause: %v", err)
	}
}
