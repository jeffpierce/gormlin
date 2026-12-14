package providerhost

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdoptLegacySources makes one pass through the canonical pending legacy refs.
// Failed enrollment never becomes a done marker. Existing authority locators
// stay private and untouched; removed/disabled desired rows are never recreated.
func AdoptLegacySources(ctx context.Context, r *Resources, a *config.Authority, _ seam.SurfaceEndpoint, log *slog.Logger) (bool, error) {
	if err := contextErr(ctx); err != nil {
		return false, err
	}
	if r == nil || r.Credentials == nil || r.Runtime == nil || r.Activation == nil || a == nil {
		return false, startupError(seam.CodePolicyUnavailable, "provider_resources_unavailable", "Provider startup resources are unavailable.")
	}
	if log == nil {
		log = slog.Default()
	}
	if err := settleStartupPublication(ctx, r, log); err != nil {
		return false, err
	}
	initial, err := a.Read(ctx)
	if err != nil {
		return false, startupMap(err, "legacy_adoption_read_failed")
	}
	if initial.Config.ProviderOrigin != config.LegacyAdoptedProviderOrigin || initial.Config.Providers == nil {
		return true, nil
	}
	complete := true
	for _, reference := range initial.Config.Providers.Desired.Credentials {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		current, err := a.Read(ctx)
		if err != nil {
			return false, startupMap(err, "legacy_adoption_read_failed")
		}
		ref, found := legacyDesiredReference(current, reference.ID)
		if !found {
			continue
		}
		kind, eligible := legacyReferenceKind(current, ref)
		if !eligible {
			continue
		}
		state, err := r.Credentials.ReadEnrollmentState(ctx, ref.SourceID, ref.ID)
		if err != nil {
			complete = false
			logLegacyAdoption(log, "failed", kind, ref, startupCause(err))
			continue
		}
		if state.SourceExists && (state.Source.AccountID != ref.AccountID || !state.Source.Enabled) ||
			state.ReferenceExists && (state.Reference.AccountID != ref.AccountID || state.Reference.SourceID != ref.SourceID || !state.Reference.Enabled) {
			complete = false
			logLegacyAdoption(log, "failed", kind, ref, "legacy_enrollment_identity_unavailable")
			continue
		}
		if state.SourceExists && state.ReferenceExists {
			continue
		}
		complete = false

		command, err := buildLegacyRetryCommand(ctx, current, r.Credentials, ref, state, log)
		if err != nil {
			logLegacyAdoption(log, "failed", kind, ref, startupCause(err))
			continue
		}
		rebuild := func(ctx context.Context, live config.Snapshot) (provideractivation.ProviderCommand, error) {
			return buildLegacyRetryCommand(ctx, live, r.Credentials, ref, state, log)
		}
		_, err = r.Activation.RecoverProviders(ctx, command.WithDelta(provideractivation.ProviderDelta{Op: "legacy_adopt", AccountID: ref.AccountID, Rebuild: rebuild}))
		if err != nil {
			if r.Runtime.Diagnostics().Held {
				_ = settleStartupPublication(ctx, r, log)
			}
			logLegacyAdoption(log, "failed", kind, ref, startupCause(err))
			continue
		}
		logLegacyAdoption(log, "adopted", kind, ref, "")
	}
	return complete, nil
}

func buildLegacyRetryCommand(ctx context.Context, snapshot config.Snapshot, credentials *credentialauthority.Authority, ref providerconfig.CredentialReference, state credentialauthority.EnrollmentState, log *slog.Logger) (provideractivation.ProviderCommand, error) {
	id := seam.NewOpaqueID()
	command, err := buildNormalizedCommand(ctx, snapshot, credentials, id, providerHostCommandSource, nil)
	if err != nil {
		return command, err
	}
	refreshLegacyExecutable(&command.Config.Desired, ref.ID, log, string(id))
	plan, intent, err := legacyEnrollmentPlan(snapshot.Config, command.Config.Desired, ref, id)
	if err != nil {
		return command, err
	}
	if state.SourceExists {
		plan.Enroll = nil
		plan.Target.ExpectedSourceRevision = state.Source.Revision
		// Subject observation belongs to the existing account/source authority.
		intent = nil
	}
	kept := command.Credentials[:0]
	for _, old := range command.Credentials {
		if old.Target.ReferenceID != ref.ID {
			kept = append(kept, old)
		}
	}
	command.Credentials = append(kept, plan)
	for _, route := range command.Config.Desired.Routes {
		if route.CredentialID == ref.ID {
			delete(command.Excluded, route.ID)
		}
	}
	if intent != nil {
		keptIntents := command.SubjectIntents[:0]
		for _, old := range command.SubjectIntents {
			if old.AccountID != intent.AccountID || old.Namespace != intent.Namespace {
				keptIntents = append(keptIntents, old)
			}
		}
		command.SubjectIntents = append(keptIntents, *intent)
	}
	if state.ReferenceExists {
		plan.Register = nil
		plan.Target.ExpectedReferenceRevision = state.Reference.Revision
		if err := retainLegacyGrants(&command, &plan, ref, state); err != nil {
			return command, err
		}
		command.Credentials[len(command.Credentials)-1] = plan
	} else {
		addLegacyGrantRevisions(&command, ref)
	}
	return command, nil
}

func legacyDesiredReference(snapshot config.Snapshot, id string) (providerconfig.CredentialReference, bool) {
	if snapshot.Config.Providers == nil {
		return providerconfig.CredentialReference{}, false
	}
	d := snapshot.Config.Providers.Desired
	accounts, vendors := map[string]bool{}, map[string]bool{}
	for _, v := range d.Vendors {
		vendors[v.ID] = v.Enabled
	}
	for _, a := range d.Accounts {
		accounts[a.ID] = a.Enabled && vendors[a.VendorID]
	}
	for _, ref := range d.Credentials {
		if ref.ID != id || !ref.Enabled || !accounts[ref.AccountID] {
			continue
		}
		for _, route := range d.Routes {
			if route.CredentialID == id && route.Enabled {
				return ref, true
			}
		}
	}
	return providerconfig.CredentialReference{}, false
}
func legacyReferenceKind(snapshot config.Snapshot, ref providerconfig.CredentialReference) (string, bool) {
	for _, route := range snapshot.Config.Providers.Desired.Routes {
		if route.CredentialID != ref.ID {
			continue
		}
		kind, _ := legacySourceLocation(snapshot.Config, route.TypeID)
		if kind != "" && ref.SourceID == legacySourceID(snapshot.Config.DataRoot, ref.AccountID, kind) {
			return kind, true
		}
	}
	return "", false
}

// legacyAdoptionFailing tracks refs reported as failing. Every pass runs in
// startLegacyAdoption's retry loop, which tries again until every ref is
// adopted, so the line that opens a ref's failure (or a changed cause) is
// that loop's one start-failing WARN for the ref, written at every level
// (FailRetried, like diag.LogRetryWarn); repeats are DEBUG.
var legacyAdoptionFailing diag.Transition

func logLegacyAdoption(log *slog.Logger, state, kind string, ref providerconfig.CredentialReference, cause string) {
	if state == "adopted" {
		adopted := []any{"module", "providerhost", "kind", kind, "account_id", ref.AccountID, "reference_id", ref.ID, "source_id", ref.SourceID}
		if !legacyAdoptionFailing.Recover(log, ref.ID, "legacy source adopted", adopted...) {
			log.Info("legacy source adopted", adopted...)
		}
		return
	}
	legacyAdoptionFailing.FailRetried(log, ref.ID, sanitizeCause(cause), "legacy source adoption "+state, "module", "providerhost", "effect", "the legacy credential is not carried into the new account model; the account may stay without its credential", "kind", kind, "account_id", ref.AccountID, "reference_id", ref.ID, "source_id", ref.SourceID, "cause", sanitizeCause(cause), diag.KeyWillRetry, true)
}
