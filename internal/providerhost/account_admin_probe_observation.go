package providerhost

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// One command owns its completed external observation across config rebases.
// This is process state, not a durable receipt store or a credential gate.
type accountProbeObservation struct {
	executed      bool
	report        *seam.CompatProbeReport
	route         providerconfig.Route
	sourceID      string
	billingLaneID string
	settings      providerconfig.CompatSettings
	observed      compatdialect.Dialect
}

func (a *AccountAdmin) planObservedProbe(ctx context.Context, snapshot config.Snapshot, state config.ProviderState,
	request seam.ProviderAccountUpdate, endpoint seam.SurfaceEndpoint, plan accountUpdatePlan, observation *accountProbeObservation) (accountUpdatePlan, error) {
	report := observation.report
	plan.probe = report
	if ctx.Err() != nil {
		report.Complete = false
		return plan, accountError(seam.CodeCancelled, "account_probe_cancelled")
	}
	for i, route := range state.Desired.Routes {
		if route.ID != observation.route.ID {
			continue
		}
		settings, err := providerconfig.DecodeCompatSettings(route.Settings)
		payer, _, payerErr := providerconfig.EffectiveRoutePolicy(route, state.Desired.Bindings)
		sourceID := ""
		for _, ref := range state.Desired.Credentials {
			if ref.ID == route.CredentialID {
				sourceID = ref.SourceID
			}
		}
		// Revision and generation changes alone never invalidate an observation.
		// Do not apply an old host's facts to a different payer or transport.
		if err != nil || payerErr != nil || (observation.billingLaneID != "" && payer != observation.billingLaneID) || route.AccountID != observation.route.AccountID || route.TypeID != observation.route.TypeID ||
			route.BillingLaneID != observation.route.BillingLaneID || route.CredentialID != observation.route.CredentialID ||
			sourceID != observation.sourceID || settings.BaseURL != observation.settings.BaseURL || settings.HostKind != observation.settings.HostKind {
			return plan, accountError(seam.CodeConfigConflict, "account_probe_target_changed")
		}
		// Preserve concurrent operator dialect edits. Only fields unchanged since
		// observation are patched; changes to other route settings are never lost.
		merged, conflicts := mergeProbeObservation(observation.settings.Dialect, settings.Dialect, observation.observed)
		if conflicts {
			return plan, accountError(seam.CodeConfigConflict, "account_probe_dialect_changed")
		}
		report.Dialect = nil
		previous := settings.Dialect.Normalize().Fields()
		for j, field := range merged.Fields() {
			view := seam.CompatDialectView{Name: seam.CompatDialectName(field.Name), State: seam.CompatDialectState(field.Field.State), Value: field.Field.Value}
			if old := previous[j].Field; old != field.Field {
				view.Previous = string(old.State) + ":" + old.Value
			}
			report.Dialect = append(report.Dialect, view)
		}
		settings.Dialect = merged
		raw, err := json.Marshal(settings)
		if err != nil {
			return plan, accountError(seam.CodeConfigInvalid, "account_probe_settings_invalid")
		}
		state.Desired.Routes[i].Settings = raw
		snapshot.Config.Providers = &state
		command, err := buildNormalizedCommand(ctx, snapshot, a.resources.Credentials, request.CommandID, "gui", &endpoint)
		if err != nil {
			return plan, a.candidateInvalid(request, state, err)
		}
		plan.command = command
		return plan, nil
	}
	return plan, accountError(seam.CodeConfigConflict, "account_probe_target_removed")
}

func mergeProbeObservation(before, current, observed compatdialect.Dialect) (compatdialect.Dialect, bool) {
	old, now, facts := before.Normalize().Fields(), current.Normalize().Fields(), observed.Normalize().Fields()
	for i, fact := range facts {
		if fact.Field.State == compatdialect.Observed && now[i].Field != old[i].Field && now[i].Field != fact.Field {
			return current, true
		}
	}
	return current.Normalize().MergeObserved(observed), false
}

func (a *AccountAdmin) markProbeSaved(report *seam.CompatProbeReport, revision uint64) {
	if report == nil {
		return
	}
	report.SaveState, report.SaveCause, report.SavedRevision = "saved", "", revision
	a.retainProbeOutcome(report)
	a.log.Info("openai-compat probe recorded", "module", "providerhost", "command_id", report.CommandID,
		"account_id", report.AccountID, "route_instance_id", report.RouteID, "billing_lane_id", report.BillingLaneID,
		"model", report.Model, "observed_revision", report.ObservedRevision, "resulting_revision", revision)
}

// External work survives even a failed config write. Return a value outcome
// rather than letting the bridge discard the report through its error channel.
func (a *AccountAdmin) finishProbeReply(request seam.ProviderAccountUpdate, observation *accountProbeObservation,
	out *seam.ProviderAccountUpdateReply, resultErr *error) {
	report := observation.report
	if report == nil {
		return
	}
	if report.SaveState == "queued" || report.SaveState == "running" {
		report.SaveState = "unsaved"
	}
	if *resultErr != nil {
		report.SaveCause = boundedCause(*resultErr)
	}
	out.SchemaVersion, out.CommandID, out.AccountID, out.Action = seam.ProviderAccountUpdateSchema, request.CommandID, request.AccountID, request.Action
	// The pending recovery owner may update its own report later. The returned
	// wire value must not share mutable state with that owner after gate release.
	copy := cloneProbeReport(*report)
	out.Probe = &copy
	a.retainProbeOutcome(report)
	a.log.Info("openai-compat probe outcome", "module", "providerhost", "command_id", request.CommandID,
		"account_id", request.AccountID, "route_instance_id", report.RouteID, "billing_lane_id", report.BillingLaneID,
		"model", report.Model, "complete", report.Complete, "save_state", report.SaveState, "cause", report.SaveCause,
		"observed_revision", report.ObservedRevision, "observed_generation", report.ObservedGeneration, "saved_revision", report.SavedRevision)
	*resultErr = nil
}
