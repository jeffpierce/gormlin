package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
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

// retryHeadlessProviderStartup starts providers until it succeeds. A failed
// start is tried again, so it is no ERROR: each is one INFO line with its
// cause, written at every level (diag.LogRetried); the one WARN is written
// besides it when the backoff reaches its maximum (the start keeps failing),
// names this failure and the first and is written at every level too
// (diag.LogRetryWarn); after failures the recovered receipt names the first,
// at every level.
func retryHeadlessProviderStartup(ctx context.Context, log *slog.Logger, currentRevision func() uint64, start headlessProviderStart) (*providerhost.Resources, error) {
	delay := headlessStartupInitialRetry
	var first slog.Attr
	warned := false
	for attempt := uint64(1); ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resources, err := start(ctx)
		if err == nil {
			if attempt > 1 {
				diag.LogDurable(log, "headless provider startup recovered", "module", string(seam.ModuleProviderHost), "receipt", true,
					"stage", "provider-host-startup", "attempts", attempt, "configuration_revision", currentRevision(), first)
			}
			return resources, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		attributes := providerStartupFailureAttributes(err)
		if attempt == 1 {
			first = slog.Group("first_failure", attributes...)
		}
		args := append([]any{
			"module", string(seam.ModuleProviderHost), "receipt", true,
			"stage", "provider-host-startup", "attempt", attempt,
			"configuration_revision", currentRevision(), "retry_ms", delay.Milliseconds(),
			"effect", "headless_provider_calls_unavailable_until_start_succeeds",
		}, attributes...)
		diag.LogRetried(log, "headless provider startup will retry", args...)
		if delay >= headlessStartupMaximumRetry && !warned {
			warned = true
			diag.LogRetryWarn(log, "headless provider startup still failing", append(args, diag.KeyWillRetry, true, first)...)
		}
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
