package policypark

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// After the ledger was deleted (bf84e719) a Raise saved the raised limit to
// settings and then failed with policy_ruling_config_receipt_deleted: the
// ruling stayed pending, so the operator's held turn never resumed. Raise now
// completes from the config authority's in-process apply result and the live
// settings, and the resumed attempt is admitted under the raised rule.
func TestRaiseReadiesTheHeldTurnUnderTheRaisedRule(t *testing.T) {
	ctx, log, root := context.Background(), slog.New(slog.DiscardHandler), t.TempDir()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	descriptor, ok := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	if !ok {
		t.Fatal("Anthropic API route descriptor missing")
	}
	seed := config.Defaults()
	seed.DataRoot = root
	seed.Providers = &config.ProviderState{RouteGenerations: map[string]int{"route": 4}, Desired: providerconfig.Desired{
		SchemaVersion: providerconfig.SchemaVersion,
		Vendors:       []providerconfig.Vendor{{ID: descriptor.VendorID, Label: "Anthropic", Enabled: true}},
		Accounts:      []providerconfig.Account{{ID: "account", VendorID: descriptor.VendorID, Label: "Personal", Enabled: true}},
		BillingLanes:  []providerconfig.BillingLane{{ID: "payer", IntendedClass: descriptor.IntendedBillingClass}},
		Credentials: []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: descriptor.CredentialClass}}}},
		Routes: []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: descriptor.ID,
			CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}}
	start := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour)
	held := seam.RequestLimitRule{PolicyID: "daily", Enabled: true, RequestLimit: 1, WindowStart: start, WindowEnd: start.Add(48 * time.Hour),
		Scope: seam.RequestLimitScope{AccountID: "account", RouteInstanceID: "route", VendorModelID: "claude-opus-5-5",
			ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "payer", IntendedClass: descriptor.IntendedBillingClass}}
	seed.RequestLimits = []seam.RequestLimitRule{held}
	heldTime := seam.TimeLimitRule{PolicyID: "elapsed", Enabled: true, LimitMilliseconds: 1000,
		WindowStart: held.WindowStart, WindowEnd: held.WindowEnd, Scope: held.Scope}
	seed.TimeLimits = []seam.TimeLimitRule{heldTime}
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	if live := authority.Current().Config.RequestLimits; len(live) != 1 || live[0].InactiveReason != "" {
		t.Fatalf("seeded request limit is not active: %+v", live)
	}

	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}
	store := conversation.NewStore(h, log)
	if err = store.EnableTranscriptFiles(filepath.Join(t.TempDir(), "transcripts")); err != nil {
		t.Fatal(err)
	}
	store.SetCurrentEndpoint(endpoint)
	store.SetStandingAgentAuthority(authority)
	operation, park, conversationID := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	view := seam.UsageAttemptView{Outcome: "held", Reason: "request_limit",
		Attribution:        seam.UsageAttribution{AttemptID: park, OperationID: operation, ConversationID: conversationID, AdmittedAt: time.Now().UTC()},
		PolicyDecision:     &seam.RequestPolicyDecision{PolicyID: held.PolicyID, Outcome: "held", Rule: &held},
		TimePolicyDecision: &seam.TimePolicyDecision{PolicyID: heldTime.PolicyID, Outcome: "held", Rule: &heldTime}}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: operation}}
	if err = store.CreatePolicyPark(ctx, view, seam.PolicyParkPreparation{Command: &seam.SendCommand{}, Accepted: &accepted}); err != nil {
		t.Fatal(err)
	}

	controller, err := NewController(store, authority, log)
	if err != nil {
		t.Fatal(err)
	}
	raise := func(limit, elapsed int64) (seam.PolicyParkRulingReceipt, error) {
		rule := held
		rule.RequestLimit = limit
		timeRule := heldTime
		timeRule.LimitMilliseconds = elapsed
		return controller.RulePolicyPark(ctx, seam.PolicyParkRulingCommand{
			CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, ParkID: park,
			Action: seam.PolicyParkRaise, Raise: &seam.ConfigPatch{RequestLimit: &rule, TimeLimit: &timeRule}})
	}
	// Settings refuse the edit: the operator gets settings' own cause and the
	// turn stays held for another ruling.
	receipt, err := raise(-1, 5000)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConfigInvalid || receipt.State != "failed" || receipt.Cause != "config_rejected" {
		t.Fatalf("rejected raise did not carry its cause: receipt=%+v err=%v", receipt, err)
	}
	if signal, err := store.ReadPolicyParkSignal(ctx, operation, park); err != nil || signal.State != "parked" {
		t.Fatalf("held turn left its hold after a rejected raise: signal=%+v err=%v", signal, err)
	}
	if got := authority.Current().Config.TimeLimits[0].LimitMilliseconds; got != 1000 {
		t.Fatalf("rejected multi-ceiling patch changed elapsed-time limit: %d", got)
	}
	receipt, err = raise(5, -1)
	if !errors.As(err, &typed) || typed.Code != seam.CodeConfigInvalid || receipt.State != "failed" {
		t.Fatalf("invalid elapsed-time patch was not rejected: receipt=%+v err=%v", receipt, err)
	}
	if got := authority.Current().Config.RequestLimits[0].RequestLimit; got != 1 {
		t.Fatalf("rejected elapsed-time patch changed request limit: %d", got)
	}
	receipt, err = raise(5, 5000)
	if err != nil || receipt.State != "ready" || receipt.ConfigReceipt == nil || receipt.ConfigReceipt.Outcome != "applied" {
		t.Fatalf("raise did not complete: receipt=%+v err=%v", receipt, err)
	}
	signal, err := store.ReadPolicyParkSignal(ctx, operation, park)
	if err != nil || signal.State != "ready" || signal.Resume == nil {
		t.Fatalf("held turn is not ready to resume: signal=%+v err=%v", signal, err)
	}
	auth, err := store.PreviewPolicyAdmission(ctx, seam.UsageAttribution{OperationID: operation, ConversationID: conversationID}, seam.PolicyParkPreparation{Resume: signal.Resume})
	if err != nil || auth == nil || len(auth.Overrides) != 2 || auth.Overrides[0].CountRule == nil || auth.Overrides[0].CountRule.RequestLimit != 5 ||
		auth.Overrides[0].ConfigRevision.IsZero() || auth.Overrides[0].ConfigCommandID != receipt.ConfigCommandID ||
		auth.Overrides[1].TimeRule == nil || auth.Overrides[1].TimeRule.LimitMilliseconds != 5000 ||
		auth.Overrides[1].ConfigRevision.String() != auth.Overrides[0].ConfigRevision.String() || auth.Overrides[1].ConfigCommandID != receipt.ConfigCommandID {
		t.Fatalf("resumed admission does not carry the raised rule: auth=%+v err=%v", auth, err)
	}
}
