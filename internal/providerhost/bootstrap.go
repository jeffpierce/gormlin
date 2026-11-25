package providerhost

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bootstrap is the headless entry to the same retry-safe provider publication.
// CLI provenance needs no fabricated window endpoint or separate credential pipe.
func Bootstrap(ctx context.Context, resources *Resources, authority *config.Authority, options BootstrapOptions) (config.Snapshot, error) {
	if authority == nil {
		return config.Snapshot{}, startupError(seam.CodePolicyUnavailable, "authority_missing", "Startup configuration is unavailable.")
	}
	if err := contextErr(ctx); err != nil {
		return config.Snapshot{}, err
	}
	session := newStartupSession(authority, resources, seam.SurfaceEndpoint{}, slog.Default())
	stop := context.AfterFunc(ctx, session.cancel)
	snapshot, err := session.Bootstrap(ctx, options)
	if err != nil {
		stop()
		_ = session.Close()
	}
	return snapshot, err
}

func (s *StartupSession) bootstrapAttempt(ctx context.Context, options BootstrapOptions) (config.Snapshot, error) {
	if s.resources == nil || s.resources.Credentials == nil || s.resources.Runtime == nil || s.resources.Activation == nil {
		return config.Snapshot{}, startupError(seam.CodePolicyUnavailable, "provider_resources_unavailable", "Provider startup resources are unavailable.")
	}
	if err := settleStartupPublication(ctx, s.resources, s.log); err != nil {
		return config.Snapshot{}, err
	}
	snapshot, err := s.authority.Read(ctx)
	if err != nil {
		return config.Snapshot{}, startupWrap(seam.CodePolicyUnavailable, "startup_read_failed", err)
	}
	live := s.resources.Runtime.Diagnostics()
	if live.Closed {
		return config.Snapshot{}, startupError(seam.CodeRouteUnavailable, "runtime_closed", "Provider runtime has closed.")
	}
	if live.ActiveRevision > 0 && snapshot.Config.Providers != nil {
		logStartupReadback(s.log, snapshot.Revision, snapshot.Revision, live.ActiveRevision)
		if err := s.installControl(); err != nil {
			return config.Snapshot{}, err
		}
		return snapshot, nil
	}
	commandID := seam.NewOpaqueID()
	build := func(ctx context.Context, live config.Snapshot) (provideractivation.ProviderCommand, error) {
		return buildProviderCommandWithIdentity(ctx, live, options, s.resources.Credentials, commandID, providerHostCommandSource, nil)
	}
	command, err := build(ctx, snapshot)
	if err != nil {
		return config.Snapshot{}, startupMap(err, "provider_startup_failed")
	}
	// Before provider control is installed a settings save does not wait for
	// this publication; if one lands meanwhile, the coordinator rebuilds the
	// bootstrap on it instead of failing startup.
	command = command.WithDelta(provideractivation.ProviderDelta{Op: "bootstrap", Rebuild: build})
	s.mu.Lock()
	s.status.CommandID = command.Config.CommandID
	s.status.ConfigRevision = snapshot.Revision
	s.mu.Unlock()
	receipt, err := s.resources.Activation.BootstrapProviders(ctx, command)
	if err != nil {
		if s.resources.Runtime.Diagnostics().Held || isUnknownProvider(err) {
			if reconcileErr := settleStartupPublication(ctx, s.resources, s.log); reconcileErr != nil {
				return config.Snapshot{}, reconcileErr
			}
		}
		// Publication can succeed before a consumer/readback error. Observe the
		// actual durable/runtime result before scheduling another bootstrap.
		current, readErr := s.authority.Read(ctx)
		if readErr != nil {
			return config.Snapshot{}, startupWrap(seam.CodePolicyUnavailable, "provider_readback_failed", readErr)
		}
		if s.resources.Runtime.Diagnostics().ActiveRevision > 0 && current.Config.Providers != nil {
			if installErr := s.installControl(); installErr != nil {
				return config.Snapshot{}, installErr
			}
			return current, nil
		}
		return config.Snapshot{}, startupMap(err, "provider_startup_failed")
	}
	final, err := verifyPublished(ctx, s.authority, s.resources.Runtime, snapshot, receipt)
	if err != nil {
		return config.Snapshot{}, err
	}
	if err := s.installControl(); err != nil {
		return config.Snapshot{}, err
	}
	if snapshot.Config.Providers == nil {
		s.log.Info("legacy profile normalized", "module", "providerhost", "command_id", command.Config.CommandID, "prior_revision", snapshot.Revision, "resulting_revision", final.Revision)
	}
	return final, nil
}

func settleStartupPublication(ctx context.Context, r *Resources, log *slog.Logger) error {
	if !r.Runtime.Diagnostics().Held {
		return nil
	}
	_, err := r.Activation.ReconcileProviders(ctx)
	if startupCause(err) == "no_pending_provider_activation" {
		_, err = r.Activation.Reconcile(ctx)
	}
	if err != nil && !r.Runtime.Diagnostics().Held && (startupCause(err) == "no_pending_provider_activation" || startupCause(err) == "no_pending_activation") {
		return nil
	}
	if err != nil {
		return startupMap(err, "provider_publication_reconcile_failed")
	}
	log.Info("startup publication reconciled", "module", "providerhost", "runtime_revision", r.Runtime.Diagnostics().ActiveRevision)
	return nil
}
