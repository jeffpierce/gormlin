package credentialauthority

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type atomicFixtureAdapter struct{}

func (atomicFixtureAdapter) Kind() string { return "fixture-source" }
func (atomicFixtureAdapter) Resolve(context.Context, SourceRecord) (ObservedCredential, error) {
	return ObservedCredential{Handle: &sourceTestProcessCredential{}, EffectiveAuthClass: seam.AuthClassSubscriptionOAuth, Outcome: seam.CredentialResolved, MutationOwner: OwnershipVendorObserver}, nil
}

// Pure fixture: no provider request, credential file, environment key or keychain.
func TestPreparedBatchFailureLeavesEverySourceAndReferenceUnpublished(t *testing.T) {
	h, err := homes.Open(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	refuse := true
	validator := func(_ context.Context, r ConfigValidationRequest) error {
		if refuse && r.Action == "register_reference" && r.ReferenceID == "ref-two" {
			return errors.New("fixture second reference refused")
		}
		return nil
	}
	a, err := New(Options{Homes: h, Logger: slog.New(slog.DiscardHandler), ConfigValidator: validator,
		Adapters: []SourceAdapter{atomicFixtureAdapter{}}, Qualifications: map[string]CredentialQualification{"fixture-class": processQualification()}})
	if err != nil {
		t.Fatal(err)
	}
	revision := seam.ConfigRevisionInt(2)
	plans := []ActivationPlan{}
	for _, id := range []string{"one", "two"} {
		target := ResolveTarget{ReferenceID: "ref-" + id, SourceID: "source-" + id, AccountID: "account-" + id, RouteInstanceID: "route-" + id, RouteTypeID: "fixture-route", Mode: seam.ExecutionModeOrdinary, ExpectedCredentialClass: "fixture-class"}
		plans = append(plans, ActivationPlan{ConfigRevision: revision, Target: target,
			Enroll: &EnrollSourceRequest{CommandID: "enroll-" + id, ConfigRevision: revision, SourceID: target.SourceID, AccountID: target.AccountID, Kind: "fixture-source", Ownership: OwnershipVendorObserver, Locator: Locator{Kind: "file", Path: "fixture-" + id}},
			Register: &RegisterReferenceRequest{CommandID: "register-" + id, ConfigRevision: revision, ReferenceID: target.ReferenceID, SourceID: target.SourceID, AccountID: target.AccountID, Enabled: true,
				Grants: []Grant{{RouteInstanceID: target.RouteInstanceID, RouteTypeID: target.RouteTypeID, Mode: target.Mode, ExpectedCredentialClass: target.ExpectedCredentialClass}}}})
	}
	batch, err := a.PrepareActivationBatch(context.Background(), ActivationBatch{ConfigRevision: revision, Plans: plans})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ApplyPreparedBatch(context.Background(), batch); err == nil {
		t.Fatal("second reference failure was accepted")
	}
	if len(a.state.sources()) != 0 || len(a.state.d.refs) != 0 {
		t.Fatal("partial batch became live")
	}
	var saved credentialsWire
	if found, err := h.Settings.ReadStored(credentialsSection, &saved); err != nil || found {
		t.Fatalf("partial batch saved: found=%v err=%v", found, err)
	}
	refuse = false
	receipts, err := a.ApplyPreparedBatch(context.Background(), batch)
	if err != nil || len(receipts) != 2 {
		t.Fatalf("retry: receipts=%d err=%v", len(receipts), err)
	}
	if _, err = h.Settings.ReadStored(credentialsSection, &saved); err != nil || len(saved.Sources) != 2 || len(saved.References) != 2 {
		t.Fatal("complete batch not saved")
	}
}
