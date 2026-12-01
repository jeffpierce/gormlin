package message

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func effortObservationJob() *dispatchJob {
	route := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 5,
		ConfigurationRevision: 1, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}}
	return &dispatchJob{binding: route.BindingProjection(), routeModel: route, op: &opState{configRevision: seam.ConfigRevisionInt(1), routeModel: seam.CloneRouteModelCoordinate(route),
		requestSettings: &seam.ModelRequestSettings{ConfiguredEffort: "xhigh", ConfiguredEffortSource: "chat", EffortSource: "none", EffortMode: seam.ModelEffortProviderDefault}}}
}

func TestLateEffortObservationReachesProviderRequest(t *testing.T) {
	job := effortObservationJob()
	latest := seam.CloneRouteModelCoordinate(job.routeModel)
	latest.ObservationID, latest.ObservationProvenance = "inventory-2", seam.RouteModelObservationUnavailable
	latest.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{
		"low": {}, "medium": {}, "high": {}, "xhigh": {}, "max": {},
	}}}
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	a := &Authority{readRouteModelChoice: func(_ context.Context, _ seam.ConfigRevision, _ seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return *latest, seam.UsageBindingMetadata{}, nil
	}}
	a.resolveEffortFromLateObservation(context.Background(), job, logger)
	req := seam.DispatchRequest{}
	applyAcceptedModelSettings(&req, job)
	if req.ReasoningEffort != "xhigh" || req.RequestSettings.Effort != "xhigh" || req.RouteModel.Capabilities == nil {
		t.Fatalf("provider request lost late configured effort: %+v", req.RequestSettings)
	}
	if !strings.Contains(output.String(), "message: configured effort resolved from late capabilities") || strings.Contains(output.String(), "configured effort not sent as configured") {
		t.Fatalf("late resolution receipt or warning state is wrong: %s", output.String())
	}
}

func TestUnknownLateEffortObservationWarnsWithDistinctCause(t *testing.T) {
	job := effortObservationJob()
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	a := &Authority{readRouteModelChoice: func(_ context.Context, _ seam.ConfigRevision, _ seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return *job.routeModel, seam.UsageBindingMetadata{}, nil
	}}
	a.resolveEffortFromLateObservation(context.Background(), job, logger)
	got := output.String()
	if strings.Count(got, "message: configured effort not sent as configured") != 1 || !strings.Contains(got, "reason=capabilities_not_yet_observed") {
		t.Fatalf("unknown capability warning was not precise and singular: %s", got)
	}
}

func TestKnownNoEffortModelDoesNotUseLateUnknownPath(t *testing.T) {
	job := effortObservationJob()
	no := false
	job.routeModel.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Supported: &no}}
	job.op.routeModel = seam.CloneRouteModelCoordinate(job.routeModel)
	job.op.requestSettings.ConfiguredEffortSource = "admin"
	reads := 0
	a := &Authority{readRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		reads++
		return seam.RouteModelCoordinate{}, seam.UsageBindingMetadata{}, nil
	}}
	var output bytes.Buffer
	log := slog.New(slog.NewTextHandler(&output, nil))
	a.resolveEffortFromLateObservation(context.Background(), job, log)
	if reads != 0 || output.Len() != 0 {
		t.Fatalf("known no-effort facts changed behavior: reads=%d logs=%s", reads, output.String())
	}
	if reason, warn := unsentEffortDecision(job.op); reason != "admin_default_not_applicable_to_model" || warn {
		t.Fatalf("known no-effort Admin behavior changed: reason=%q warn=%v", reason, warn)
	}
}

func TestLateEffortRevisionChangeHasAccurateWarningCause(t *testing.T) {
	job := effortObservationJob()
	latest := seam.CloneRouteModelCoordinate(job.routeModel)
	latest.ConfigurationRevision = 2
	latest.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{"xhigh": {}}}}
	var output bytes.Buffer
	a := &Authority{readRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return *latest, seam.UsageBindingMetadata{}, nil
	}}
	a.resolveEffortFromLateObservation(context.Background(), job, slog.New(slog.NewTextHandler(&output, nil)))
	if !strings.Contains(output.String(), "reason=route_configuration_changed") || strings.Contains(output.String(), "reason=capabilities_not_yet_observed") {
		t.Fatalf("revision mismatch warning did not name its cause: %s", output.String())
	}
	if job.op.requestSettings.Effort != "" || job.routeModel.Capabilities != nil {
		t.Fatalf("new revision facts were applied to the accepted request: settings=%+v route=%+v", job.op.requestSettings, job.routeModel)
	}
}

func TestEmptyLateEffortFactsAgreeWithUnsentDecision(t *testing.T) {
	job := effortObservationJob()
	latest := seam.CloneRouteModelCoordinate(job.routeModel)
	latest.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{}}}
	var output bytes.Buffer
	a := &Authority{readRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return *latest, seam.UsageBindingMetadata{}, nil
	}}
	a.resolveEffortFromLateObservation(context.Background(), job, slog.New(slog.NewTextHandler(&output, nil)))
	reason, warn := unsentEffortDecision(job.op)
	if reason != "model_has_no_effort_control" || !warn || !strings.Contains(output.String(), "reason=model_has_no_effort_control") || !strings.Contains(output.String(), `native_effort=""`) {
		t.Fatalf("empty facts disagree with unsent decision: reason=%q warn=%v log=%s", reason, warn, output.String())
	}
}

func TestLateKnownNoEffortAdminDefaultLeavesInfoReceipt(t *testing.T) {
	job := effortObservationJob()
	job.op.requestSettings.ConfiguredEffortSource = "admin"
	latest := seam.CloneRouteModelCoordinate(job.routeModel)
	no := false
	latest.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Supported: &no}}
	var output bytes.Buffer
	a := &Authority{readRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return *latest, seam.UsageBindingMetadata{}, nil
	}}
	a.resolveEffortFromLateObservation(context.Background(), job, slog.New(slog.NewTextHandler(&output, nil)))
	got := output.String()
	if !strings.Contains(got, "message: admin default effort not applicable to model") || !strings.Contains(got, "resolution=admin_default_not_applicable_to_model") || strings.Contains(got, "configured effort not sent as configured") {
		t.Fatalf("late admin resolution did not leave its INFO receipt: %s", got)
	}
	if reason, warn := unsentEffortDecision(job.op); reason != "admin_default_not_applicable_to_model" || warn {
		t.Fatalf("published Admin decision = %q warn=%v", reason, warn)
	}
}

func TestLateEffortResolutionRequalifiesThinkingUnderPublishedSettings(t *testing.T) {
	job := effortObservationJob()
	job.binding.VendorModelID = "claude-sonnet-5-5"
	job.routeModel.VendorModelID = "claude-sonnet-5-5"
	job.op.routeModel = seam.CloneRouteModelCoordinate(job.routeModel)
	job.op.requestSettings.Thinking = "off"
	job.op.requestSettings.Effort = "xhigh"
	qualifyThinkingPreference(job.op.requestSettings, job.binding, job.routeModel)
	if job.op.requestSettings.ThinkingReason != "thinking_off_requires_effort_high_or_below" {
		t.Fatalf("initial thinking qualification = %q", job.op.requestSettings.ThinkingReason)
	}
	latest := seam.CloneRouteModelCoordinate(job.routeModel)
	latest.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{"high": {}}}}
	var output bytes.Buffer
	a := &Authority{readRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return *latest, seam.UsageBindingMetadata{}, nil
	}}
	a.resolveEffortFromLateObservation(context.Background(), job, slog.New(slog.NewTextHandler(&output, nil)))
	if job.op.requestSettings.Effort != "high" || job.op.requestSettings.ThinkingDisposition != "applied" || job.op.requestSettings.ThinkingReason != "anthropic_thinking_off_between_tools" {
		t.Fatalf("late published settings were not requalified: %+v", job.op.requestSettings)
	}
	if !strings.Contains(output.String(), "thinking_disposition=applied") || !strings.Contains(output.String(), "thinking_reason=anthropic_thinking_off_between_tools") {
		t.Fatalf("late resolution warning omitted requalified thinking: %s", output.String())
	}
}
