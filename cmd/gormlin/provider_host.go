package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// startHostProviders is shared by window and headless startup. It returns only
// after the runtime and durable configuration agree and CLI writers are admitted.
func startHostProviders(ctx context.Context, authority *config.Authority, db *homes.Homes, usageStore *usage.Store, flags cliFlags, log *slog.Logger, registry *tools.Registry, startConfig func() error) (_ *providerhost.Resources, err error) {
	defer func() {
		if err == nil {
			return
		}
		var typed seam.TypedError
		if errors.As(err, &typed) {
			log.Error("provider host startup retry failed", "effect", "provider_calls_unavailable", "module", "config", "receipt", true, "code", typed.Code, "phase", typed.Phase, "cause_source", typed.UnderlyingCause.Source, "cause_type", typed.UnderlyingCause.Type)
		} else {
			log.Error("provider host startup retry failed", "module", "config", "receipt", true, "cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
		}
	}()
	resources, options, err := openHostProviderResources(ctx, authority, db, usageStore, flags, log, registry)
	if err != nil {
		return nil, err
	}
	if resources == nil {
		if err := startConfig(); err != nil {
			return nil, err
		}
		log.Info("provider host ready", "module", "config", "receipt", true, "mode", "legacy", "configuration_revision", authority.Current().Revision)
		return nil, nil
	}
	if _, err = providerhost.Bootstrap(ctx, resources, authority, options); err != nil {
		return nil, errors.Join(err, closeHostProviders(resources, log))
	}
	if err = startConfig(); err != nil {
		return nil, errors.Join(err, closeHostProviders(resources, log))
	}
	actual := resources.Runtime.Diagnostics()
	if actual.Held {
		return nil, errors.Join(fmt.Errorf("provider host: runtime is held after bootstrap"), closeHostProviders(resources, log))
	}
	log.Info("provider host ready", "module", "config", "receipt", true, "mode", "coordinated", "configuration_revision", actual.ActiveRevision, "binding_count", actual.ActiveBindings)
	return resources, nil
}

// providerStartupFailureAttributes names a provider startup failure for a retry
// line on both boot paths. A typed error gives its typed cause fields only; an
// untyped one gives its type and text, as startHostProviders already logs it.
func providerStartupFailureAttributes(err error) []any {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		attributes := []any{"cause_type", typed.UnderlyingCause.Type,
			"cause_source", typed.UnderlyingCause.Source, "code", typed.Code}
		if typed.Phase != "" {
			attributes = append(attributes, "cause_stage", typed.Phase)
		}
		return attributes
	}
	return []any{"cause_type", fmt.Sprintf("%T", err), "cause", err.Error()}
}

// This is an optional legacy/default discovery hint. Each normalized route
// validates and prepares its own executable; one bad route cannot stop Open.
func providerHostBinary(snapshot config.Snapshot, flags cliFlags) (string, error) {
	if snapshot.Config.Providers == nil {
		return flags.codexExecutable, nil
	}
	for _, route := range snapshot.Config.Providers.Desired.Routes {
		if !route.Enabled || route.TypeID != routeTypeCodexAppServer {
			continue
		}
		var settings struct{ Executable string }
		if json.Unmarshal(route.Settings, &settings) == nil && filepath.IsAbs(settings.Executable) && !strings.ContainsAny(settings.Executable, "\r\n\x00{}%$") {
			return settings.Executable, nil
		}
	}
	return "", nil
}

func closeHostProviders(resources *providerhost.Resources, log *slog.Logger) error {
	if resources == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), providerhost.ShutdownTimeout)
	defer cancel()
	err := resources.Close(ctx)
	state, _ := resources.ObserveClose()
	if !state.Retired {
		// The reporting budget does not release the outer application graph.
		// Rejoin the same retained cleanup owner before root stores can unwind.
		log.Warn("provider host shutdown owner retained", "module", "config", "receipt", true,
			"effect", "dependent_owners_retained_until_actual_retirement", "cause", err)
		// A settled cleanup error can retain this join indefinitely. A repeated
		// Close returning that same error is not evidence of native retirement.
		err = errors.Join(err, resources.WaitRetired(context.Background()))
	}
	if err != nil {
		log.Error("provider host shutdown failed", append([]any{"module", "config", "receipt", true,
			"cause", err.Error(), "effect", "some_provider_resources_may_not_have_closed"}, resources.ShutdownProgress()...)...)
	} else {
		log.Info("provider host shutdown complete", append([]any{"module", "config", "receipt", true},
			resources.ShutdownProgress()...)...)
	}
	return err
}
