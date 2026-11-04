package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

const (
	headlessStartupInitialRetry = 250 * time.Millisecond
	headlessStartupMaximumRetry = 10 * time.Second
)

func startHeadlessProviders(ctx context.Context, authority *config.Authority, db *homes.Homes, usageStore *usage.Store, flags cliFlags, log *slog.Logger, startConfig func() error) (*providerhost.Resources, error) {
	return retryHeadlessProviderStartup(ctx, log, func() uint64 {
		return authority.Current().Revision
	}, func(attemptCtx context.Context) (*providerhost.Resources, error) {
		return startHostProviders(attemptCtx, authority, db, usageStore, flags, log, nil, startConfig)
	})
}

type headlessProviderStart func(context.Context) (*providerhost.Resources, error)

func retryHeadlessProviderStartup(ctx context.Context, log *slog.Logger, currentRevision func() uint64, start headlessProviderStart) (*providerhost.Resources, error) {
	delay := headlessStartupInitialRetry
	for attempt := uint64(1); ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resources, err := start(ctx)
		if err == nil {
			if attempt > 1 {
				log.Info("headless provider startup recovered", "module", string(seam.ModuleProviderHost), "receipt", true,
					"stage", "provider-host-startup", "attempts", attempt, "configuration_revision", currentRevision())
			}
			return resources, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		attributes := headlessStartupFailureAttributes(err)
		// Warn once on the transition to failing; the identical retries that follow are DEBUG.
		level := slog.LevelDebug
		if attempt == 1 {
			level = slog.LevelWarn
		}
		log.Log(ctx, level, "headless provider startup will retry", append([]any{
			"module", string(seam.ModuleProviderHost), "receipt", true,
			"stage", "provider-host-startup", "attempt", attempt,
			"configuration_revision", currentRevision(), "retry_ms", delay.Milliseconds(),
			"effect", "headless_provider_calls_unavailable_until_start_succeeds",
		}, attributes...)...)
		if !waitStartupRetry(ctx, delay) {
			return nil, ctx.Err()
		}
		if delay < headlessStartupMaximumRetry {
			delay *= 2
			if delay > headlessStartupMaximumRetry {
				delay = headlessStartupMaximumRetry
			}
		}
	}
}

func headlessStartupFailureAttributes(err error) []any {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		attributes := []any{"cause_type", typed.UnderlyingCause.Type,
			"cause_source", typed.UnderlyingCause.Source, "code", typed.Code}
		if typed.Phase != "" {
			attributes = append(attributes, "cause_stage", typed.Phase)
		}
		return attributes
	}
	return []any{"cause_type", fmt.Sprintf("%T", err)}
}
