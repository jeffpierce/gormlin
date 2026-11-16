package providerhost

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provider/compatinfo"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const probeTimeout = 90 * time.Second

// planProbe is the operator-run dialect probe of one OpenAI-compatible
// account. It runs through the account's active route lease (so it uses the
// stored key and the exact route generation), writes what it observed into the
// route settings as an ordinary provider command, and reports every step.
// Nothing runs this on its own. Each chat, including the parameter retry, is accounted.
func (a *AccountAdmin) planProbe(ctx context.Context, snapshot config.Snapshot, state config.ProviderState,
	request seam.ProviderAccountUpdate, endpoint seam.SurfaceEndpoint, base accountUpdatePlan, observations ...*accountProbeObservation) (accountUpdatePlan, error) {
	plan := base
	observation := &accountProbeObservation{}
	if len(observations) > 0 && observations[0] != nil {
		observation = observations[0]
	}
	if observation.executed {
		return a.planObservedProbe(ctx, snapshot, state, request, endpoint, plan, observation)
	}
	routeIndex := -1
	for i, route := range state.Desired.Routes {
		if route.AccountID == request.AccountID && route.TypeID == providerconfig.RouteTypeOpenAICompatHTTP {
			if routeIndex >= 0 {
				return plan, accountError(seam.CodeConfigConflict, "account_probe_routes_ambiguous")
			}
			routeIndex = i
		}
	}
	if routeIndex < 0 {
		return plan, accountError(seam.CodeConfigConflict, "account_has_no_probe")
	}
	route := state.Desired.Routes[routeIndex]
	if request.Model == "" || len(request.Model) > 256 {
		return plan, accountError(seam.CodeProtocolUnqualified, "account_probe_model_required")
	}
	settings, err := providerconfig.DecodeCompatSettings(route.Settings)
	if err != nil {
		return plan, accountError(seam.CodeConfigInvalid, "account_probe_settings_invalid")
	}
	resolved, rerr := resolveAccountRouteSelected(snapshot.Config.Providers.Desired, snapshot.Config.Providers.RouteGenerations,
		snapshot.Revision, request.AccountID, route.ID)
	if rerr != nil {
		return plan, accountError(seam.CodeRouteUnavailable, "account_probe_route_unavailable")
	}
	lease, err := a.resources.Runtime.AcquireRoute(ctx, resolved.ConfigRevision,
		providerruntime.ResourceKey{RouteInstanceID: seam.OpaqueID(route.ID), Generation: resolved.RouteGeneration},
		seam.OpaqueID(route.AccountID), seam.OpaqueID(route.TypeID), seam.CredentialReferenceID(resolved.CredentialReferenceID))
	if err != nil || lease == nil {
		return plan, accountError(seam.CodeRouteUnavailable, "account_probe_route_unavailable")
	}
	defer lease.Release(context.Background())
	cred, ok := lease.Credential().(seam.HTTPCredentialHandle)
	if !ok {
		return plan, accountError(seam.CodeCredentialUnavailable, "account_probe_credential_unavailable")
	}
	accounting, err := a.probeUsage(ctx, snapshot, route, request, cred)
	if err != nil {
		return plan, err
	}
	host := ""
	if u, perr := url.Parse(settings.BaseURL); perr == nil {
		host = u.Hostname()
	}
	a.log.Info("openai-compat probe started", "module", "providerhost", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "route_instance_id", route.ID, "billing_lane_id", accounting.Attribution.Metadata.BillingLaneID, "credential_source", accounting.Attribution.CredentialSource,
		"config_revision", snapshot.Revision, "generation", resolved.RouteGeneration, "host", host, "host_kind", settings.HostKind,
		"model", request.Model, "dialect_before", compatdialectSummary(settings.Dialect))
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	report := &seam.CompatProbeReport{Host: host, Model: request.Model,
		SaveState: "running", CommandID: request.CommandID, AccountID: request.AccountID,
		RouteID: route.ID, BillingLaneID: accounting.Attribution.Metadata.BillingLaneID, ObservedRevision: snapshot.Revision,
		ObservedGeneration: resolved.RouteGeneration, ObservedAt: time.Now().UTC().Format(time.RFC3339),
		Steps: []seam.CompatProbeStep{}, Attempts: []seam.CompatProbeAttempt{}, Dialect: []seam.CompatDialectView{}}
	observation.report, observation.route, observation.settings = report, route, settings
	observation.billingLaneID = report.BillingLaneID
	a.retainProbeOutcome(report)
	accounting.Progress = func(attempt seam.CompatProbeAttempt) { a.probeAttemptProgress(report, attempt) }
	result, perr := compatinfo.Probe(pctx, client, settings, cred, request.Model, accounting)
	if pctx.Err() != nil {
		perr = pctx.Err()
	}
	report.ModelCount, report.Complete, report.StepsSucceeded = result.ModelCount, perr == nil, result.StepsSucceeded
	report.Attempts = cloneProbeAttempts(result.Attempts)
	observation.executed = true
	observation.observed = result.Dialect
	for _, ref := range state.Desired.Credentials {
		if ref.ID == route.CredentialID {
			observation.sourceID = ref.SourceID
		}
	}
	for _, s := range result.Steps {
		report.Steps = append(report.Steps, seam.CompatProbeStep{Name: s.Name, OK: s.OK, Cause: s.Cause, DurationMS: s.DurationMS})
	}
	previous := settings.Dialect.Normalize().Fields()
	for i, nf := range result.Merged.Fields() {
		view := seam.CompatDialectView{Name: seam.CompatDialectName(nf.Name), State: seam.CompatDialectState(nf.Field.State), Value: nf.Field.Value}
		if p := previous[i].Field; p != nf.Field {
			view.Previous = string(p.State) + ":" + p.Value
		}
		report.Dialect = append(report.Dialect, view)
	}
	for _, c := range result.Changes {
		level := a.log.Info
		if c.Disagreement {
			level = a.log.Warn
		}
		level("openai-compat probe observed a dialect field", "module", "providerhost", "command_id", request.CommandID,
			"account_id", request.AccountID, "field", c.Name, "previous", string(c.Previous.State)+":"+c.Previous.Value,
			"observed", c.New.Value, "disagreement", c.Disagreement)
	}
	if perr != nil {
		cause := compatinfo.Cause(perr)
		a.log.Info("openai-compat probe interrupted", "module", "providerhost", "command_id", request.CommandID,
			"account_id", request.AccountID, "route_instance_id", route.ID, "cause", cause, "steps", len(result.Steps))
		return plan, accountErrorMessage(seam.CodeProviderRejected, "account_probe_failed", probeFailureMessage(result.Steps, cause))
	}
	if info, serr := compatinfo.AccountInfo(pctx, client, settings, cred); serr == nil {
		report.Account = &seam.CompatAccountView{LimitRemaining: info.LimitRemaining, UsageDaily: info.UsageDaily,
			UsageWeekly: info.UsageWeekly, UsageMonthly: info.UsageMonthly, IsFreeTier: info.IsFreeTier,
			ObservedAt: info.ObservedAt.UTC().Format(time.RFC3339)}
	}
	if pctx.Err() != nil {
		report.Complete = false
		return plan, accountError(seam.CodeCancelled, "account_probe_cancelled")
	}
	return a.planObservedProbe(ctx, snapshot, state, request, endpoint, plan, observation)
}
