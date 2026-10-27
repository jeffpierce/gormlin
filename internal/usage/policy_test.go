package usage_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	usage "github.com/jeffpierce/gormlin/internal/usage"
)

type policyFixture struct {
	ctx       context.Context
	ledger    *homes.Homes
	authority *config.Authority
	store     *usage.Store
	binding   catalog.ModelBinding
	account   catalog.Account
	scope     seam.RequestLimitScope
	revision  seam.ConfigRevision
	admitted  time.Time
}

func newPolicyFixture(t *testing.T, limit int64) *policyFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	root := t.TempDir()
	l, err := homes.Open(filepath.Dir(filepath.Join(root, "usage.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seed := config.Defaults().WithDataRoot(root)
	authority, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	binding := seed.Bindings[0]
	account, err := catalog.AccountByID(string(binding.Coordinate.AccountID))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	metadata, err := config.BindingMetadata(seed, binding.Coordinate)
	if err != nil {
		t.Fatal(err)
	}
	scope := seam.RequestLimitScope{AccountID: string(binding.Coordinate.AccountID), RouteInstanceID: string(binding.Coordinate.RouteInstanceID), VendorModelID: binding.Coordinate.VendorModelID, ExecutionMode: binding.Coordinate.ExecutionMode, BillingLaneID: metadata.BillingLaneID, IntendedClass: metadata.IntendedClass}
	rule := seam.RequestLimitRule{PolicyID: "policy-test", Scope: scope, Enabled: true, RequestLimit: limit, WindowStart: start, WindowEnd: start.Add(time.Hour)}
	receipt, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "policy-test-config", ExpectedRevision: 1, Source: "test", Patch: seam.ConfigPatch{RequestLimit: &rule}})
	if err != nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil {
		t.Fatalf("apply request policy: %+v %v", receipt, err)
	}
	store := usage.NewStore(l, nil)
	store.RequirePolicy()
	return &policyFixture{ctx: ctx, ledger: l, authority: authority, store: store, binding: binding, account: account, scope: scope, revision: seam.ConfigRevisionInt(int64(*receipt.ResultingRevision)), admitted: start.Add(time.Minute)}
}

func (f *policyFixture) attribution(id string, revision seam.ConfigRevision) seam.UsageAttribution {
	coord := f.binding.Coordinate
	return seam.UsageAttribution{
		AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID(id + "-operation"), ConversationID: seam.OpaqueID("conversation-policy-test"), HeadID: seam.OpaqueID("head-policy-test"),
		RequestedBinding: coord, SelectedBinding: coord, ConfigRevision: revision, AdmittedAt: f.admitted,
		Metadata: seam.UsageBindingMetadata{VendorID: f.account.VendorID, BillingLaneID: f.account.BillingLaneID, IntendedClass: f.account.IntendedLane},
	}
}

func requirePolicyCode(t *testing.T, err error, want seam.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s", want)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != want {
		t.Fatalf("error = %v, want typed code %s", err, want)
	}
}

func TestPolicyAtomicCompetingAdmissions(t *testing.T) {
	f := newPolicyFixture(t, 1)
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wait sync.WaitGroup
	for _, id := range []string{"policy-race-a", "policy-race-b"} {
		wait.Add(1)
		go func(id string) {
			defer wait.Done()
			<-start
			errs <- f.store.BeginAttempt(f.ctx, f.attribution(id, f.revision))
		}(id)
	}
	close(start)
	wait.Wait()
	close(errs)
	var admitted, held int
	for err := range errs {
		if err == nil {
			admitted++
		} else {
			requirePolicyCode(t, err, seam.CodeRequestLimit)
			held++
		}
	}
	if admitted != 1 || held != 1 {
		t.Fatalf("competing admissions: admitted=%d held=%d", admitted, held)
	}
}

func TestPolicyQualifiedNoEffectReleasesAndFencesLateEffect(t *testing.T) {
	f := newPolicyFixture(t, 1)
	first := f.attribution("policy-release-a", f.revision)
	if err := f.store.BeginAttempt(f.ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := f.store.FinishAttempt(f.ctx, first.AttemptID, seam.UsageAttemptResult{Outcome: "failed", NoEffectQualified: true, FinishedAt: f.admitted.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.MarkEffect(f.ctx, first.AttemptID, seam.UsageEffect{ObservedAt: f.admitted.Add(2 * time.Second)}); err == nil {
		t.Fatal("late provider effect accepted after terminal no-effect release")
	}
	second := f.attribution("policy-release-b", f.revision)
	if err := f.store.BeginAttempt(f.ctx, second); err != nil {
		t.Fatalf("released slot was not reusable: %v", err)
	}
	if err := f.store.FinishAttempt(f.ctx, second.AttemptID, seam.UsageAttemptResult{Outcome: "failed", FinishedAt: f.admitted.Add(3 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.MarkEffect(f.ctx, second.AttemptID, seam.UsageEffect{ObservedAt: f.admitted.Add(4 * time.Second)}); err == nil {
		t.Fatal("late provider effect accepted after an unconfirmed terminal attempt")
	}
	summary, err := f.store.PolicySummary(f.ctx, seam.RequestPolicyQuery{Scope: f.scope, WindowStart: f.admitted.Add(-time.Minute), WindowEnd: f.admitted.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Occupied != 1 || summary.Released != 1 {
		t.Fatalf("release accounting: %+v", summary)
	}
}

func TestPolicyOccupancySurvivesConfigRevision(t *testing.T) {
	f := newPolicyFixture(t, 1)
	first := f.attribution("policy-revision-a", f.revision)
	if err := f.store.BeginAttempt(f.ctx, first); err != nil {
		t.Fatal(err)
	}
	rule := seam.RequestLimitRule{PolicyID: "policy-test", Scope: f.scope, Enabled: true, RequestLimit: 1, WindowStart: f.admitted.Add(-time.Minute), WindowEnd: f.admitted.Add(time.Hour)}
	receipt, err := f.authority.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "policy-test-config-revision", ExpectedRevision: 2, Source: "test", Patch: seam.ConfigPatch{RequestLimit: &rule}})
	if err != nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil {
		t.Fatalf("edit request policy: %+v %v", receipt, err)
	}
	second := f.attribution("policy-revision-b", seam.ConfigRevisionInt(int64(*receipt.ResultingRevision)))
	requirePolicyCode(t, f.store.BeginAttempt(f.ctx, second), seam.CodeRequestLimit)
	summary, err := f.store.PolicySummary(f.ctx, seam.RequestPolicyQuery{Scope: f.scope, WindowStart: rule.WindowStart, WindowEnd: rule.WindowEnd})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Occupied != 1 || summary.Held != 1 {
		t.Fatalf("revision edit reset occupancy: %+v", summary)
	}
}
