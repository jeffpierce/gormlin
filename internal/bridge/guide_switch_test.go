package bridge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Chat meter's reading for a conversation after a model switch used the
// previous model's counted input against the new target's window. The guide
// the request carries depends on that window (full guide on a large window,
// first section on a 4,096-token runner), so switching from a full-guide model
// to a 4,096 runner reported the old model's 3,802-token request, and the
// reverse switch reported the small model's shorter request and undercounted
// the full guide the new model will carry. The meter must ask the target's
// next-request estimator instead of reusing another model's count.

type meterTestUsage struct {
	latest *seam.UsageAttemptView
	recent []seam.UsageAttemptView
}

func (u *meterTestUsage) Summary(context.Context, seam.UsageSummaryRequest) (seam.UsageSummaryReply, error) {
	return seam.UsageSummaryReply{}, nil
}

func (u *meterTestUsage) LatestConversationAttempt(context.Context, seam.OpaqueID) (*seam.UsageAttemptView, error) {
	return u.latest, nil
}

func (u *meterTestUsage) RecentConversationAttempts(context.Context, seam.OpaqueID, int) ([]seam.UsageAttemptView, error) {
	return u.recent, nil
}

type meterTestDiscovery struct {
	limit                int64
	routeModel           string
	credentialGeneration int64
}

func (d *meterTestDiscovery) Read(context.Context, seam.BindingCoordinate) (modeldiscovery.Snapshot, error) {
	return modeldiscovery.Snapshot{}, nil
}

func (d *meterTestDiscovery) Refresh(context.Context, seam.BindingCoordinate) (modeldiscovery.Observation, error) {
	return modeldiscovery.Observation{}, nil
}

func (d *meterTestDiscovery) ReadRoute(_ context.Context, _ uint64, coord modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error) {
	finished := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	limit := d.limit
	return modeldiscovery.RouteSnapshot{
		RequestedRoute: coord,
		Current:        true,
		LastSuccess: &modeldiscovery.RouteObservation{
			ID:                   "obs-" + seam.OpaqueID(d.routeModel),
			FinishedAt:           &finished,
			CredentialGeneration: d.credentialGeneration,
			Outcome:              modeldiscovery.Success,
			Models:               []seam.ProviderModel{{ID: d.routeModel, InputTokenLimit: &limit}},
		},
	}, nil
}

type meterTestAuthority struct {
	target   seam.ContextWindowTarget
	estimate seam.ContextRequestEstimate
	calls    int
}

func (a *meterTestAuthority) Send(context.Context, seam.SendCommand, message.Sink) (seam.Accepted, error) {
	return seam.Accepted{}, errors.New("unused")
}

func (a *meterTestAuthority) Cancel(context.Context, seam.OpaqueID) (seam.CancelOutcome, error) {
	return "", errors.New("unused")
}

func (a *meterTestAuthority) EstimateNextRequest(_ context.Context, target seam.ContextWindowTarget) (seam.ContextRequestEstimate, error) {
	a.calls++
	a.target = target
	return a.estimate, nil
}

func meterRouteIntent(model string) seam.RouteModelIntent {
	return seam.RouteModelIntent{
		AccountID: "acct-1", RouteInstanceID: "route-1", RouteTypeID: "route-type-1",
		RouteGeneration: 1, CredentialReference: "cred-ref-1", CredentialGeneration: 2,
		ConfigurationRevision: 7, BillingLaneID: "lane-1", VendorModelID: model,
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "obs-" + seam.OpaqueID(model),
	}
}

func meterAttemptView(choice seam.RouteModelIntent, input int64, at time.Time) seam.UsageAttemptView {
	return seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			ConversationID:     "conv-switch",
			AttemptID:          "attempt-old",
			SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: choice, ObservationAt: at},
			AdmittedAt:         at,
		},
		FinishedAt: &at,
		LastObservation: &seam.UsageObservation{
			Scope:      "request_cumulative",
			Complete:   true,
			Counters:   seam.UsageCounters{InputTokens: &input},
			ObservedAt: at,
		},
	}
}

func runMeterSwitch(t *testing.T, oldModel string, oldTokens int64, newModel string, newLimit, estimatorTokens int64) (seam.ContextWindowMeasurement, *meterTestAuthority) {
	t.Helper()
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	oldChoice, newChoice := meterRouteIntent(oldModel), meterRouteIntent(newModel)
	oldView := meterAttemptView(oldChoice, oldTokens, at)
	usage := &meterTestUsage{latest: &oldView, recent: []seam.UsageAttemptView{oldView}}
	discovery := &meterTestDiscovery{limit: newLimit, routeModel: newModel, credentialGeneration: newChoice.CredentialGeneration}
	authority := &meterTestAuthority{estimate: seam.ContextRequestEstimate{
		InputTokens: estimatorTokens, ToolTokens: 400, HistoryEntries: 2,
	}}
	deps := Deps{Usage: usage, ModelDiscovery: discovery, Authority: authority}
	req := seam.UsageSummaryRequest{ContextConversationID: "conv-switch", SelectedRouteModel: &newChoice}
	return measureContextWindow(context.Background(), deps, req, seam.UsageLiveProjection{}), authority
}

func TestChatMeterAfterGuidedWindowSwitchUsesTargetEstimate(t *testing.T) {
	// Forward: a 262144-window model whose counted request carried the full
	// guide (3802 tokens) switched to a 4096-token runner whose next request
	// carries only the guide prefix. The old count overstates the target.
	m, authority := runMeterSwitch(t, "full-guide-model", 3802, "runner-4k", 4096, 1310)
	if authority.calls != 1 {
		t.Fatalf("Chat meter returned %s/%s input=%d after switching models without asking the target estimator; stale cross-model count",
			m.Status, m.MeasurementSource, valueOrZero(m.InputTokens))
	}
	if m.MeasurementSource != seam.ContextMeasurementNextRequestEstimate || m.Reason == "cross_model_estimate" {
		t.Fatalf("Chat meter after switch has source=%q reason=%q, want the target next-request estimate instead of the old model's count",
			m.MeasurementSource, m.Reason)
	}
	if m.InputTokens == nil || *m.InputTokens != 1310 {
		t.Fatalf("Chat meter reports input %d after a 3802-token full-guide request switched to a 4096 runner, want the target estimate 1310",
			valueOrZero(m.InputTokens))
	}
	if m.WindowTokens == nil || *m.WindowTokens != 4096 || m.ModelID != "runner-4k" {
		t.Fatalf("Chat meter window=%d model=%q, want 4096 on runner-4k", valueOrZero(m.WindowTokens), m.ModelID)
	}
	if authority.target.RouteModel == nil || authority.target.RouteModel.VendorModelID != "runner-4k" {
		t.Fatalf("target estimator was called for %+v, want the selected 4096 runner", authority.target.RouteModel)
	}

	// Reverse: a 4096 runner's shorter count (1180) switched to a 262144-window
	// model whose next request carries the full guide (3620 tokens). The old
	// count would undercount the request the new model will send.
	m, authority = runMeterSwitch(t, "runner-4k", 1180, "full-guide-model", 262144, 3620)
	if authority.calls != 1 {
		t.Fatalf("reverse Chat meter returned %s/%s input=%d without the target estimator; stale cross-model count",
			m.Status, m.MeasurementSource, valueOrZero(m.InputTokens))
	}
	if m.MeasurementSource != seam.ContextMeasurementNextRequestEstimate || m.Reason == "cross_model_estimate" {
		t.Fatalf("reverse Chat meter has source=%q reason=%q, want the target next-request estimate",
			m.MeasurementSource, m.Reason)
	}
	if m.InputTokens == nil || *m.InputTokens != 3620 {
		t.Fatalf("reverse Chat meter reports input %d after a 1180-token request switched to the full-guide model, want the target estimate 3620",
			valueOrZero(m.InputTokens))
	}
	if m.WindowTokens == nil || *m.WindowTokens != 262144 || m.ModelID != "full-guide-model" {
		t.Fatalf("reverse Chat meter window=%d model=%q, want 262144 on full-guide-model", valueOrZero(m.WindowTokens), m.ModelID)
	}
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}
