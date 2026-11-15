// Package provideractivation coordinates the common ConfigAuthority with leased
// runtime publication. It never owns a second desired-state store.
package provideractivation

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Options struct {
	Config    *config.Authority
	Homes     *homes.Homes
	Runtime   *providerruntime.Registry
	Logger    *slog.Logger
	Providers *ProviderOptions
}
type Authority struct {
	config          *config.Authority
	runtime         *providerruntime.Registry
	log             *slog.Logger
	gate            chan struct{}
	pending         *pendingControl
	providers       *ProviderOptions
	pendingProvider *pendingProvider
	resourceCount   atomic.Int64
	cleanupMu       sync.Mutex
	cleanupQueue    []providerruntime.ResourceOwner
	cleanupRunning  bool
	cleanupChanged  chan struct{}
	cleanupErr      error
	cleanupHeld     []providerruntime.ResourceOwner
	cleanupUnowned  []PreparedRoute
}
type pendingControl struct {
	prepared *config.PreparedControlChange
	expected uint64
	next     config.Snapshot
}

func New(options Options) (*Authority, error) {
	if options.Config == nil || options.Homes == nil || options.Runtime == nil {
		return nil, failure("activation_dependencies_missing")
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.Providers != nil && (options.Providers.Credentials == nil || options.Providers.Generations == nil || options.Providers.Factory == nil) {
		return nil, failure("provider_dependencies_missing")
	}
	var providers *ProviderOptions
	if options.Providers != nil {
		copied := *options.Providers
		providers = &copied
	}
	return &Authority{config: options.Config, runtime: options.Runtime, log: options.Logger, gate: make(chan struct{}, 1), providers: providers}, nil
}

// InstallControl is called by host composition before admissions. Runtime must
// already be bootstrapped to the exact durable configuration revision. Failure
// is explicit; callers must not fall back to an uncoordinated writer.
func (a *Authority) InstallControl() error {
	return a.config.SetControlDelegate(a.ApplyConfig)
}
func (a *Authority) take(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case a.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (a *Authority) release() { <-a.gate }
func failure(cause string) error {
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: "Provider configuration could not be applied (" + cause + ").", UnderlyingCause: seam.UnderlyingCause{Source: "provider-activation", Type: cause}}
}
