package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type nativeResourceBundle struct {
	executable string
	homes      *managedhome.Manager
	launcher   *managedprocess.Launcher
	broker     *managedbroker.Coordinator
	recovery   *codex.ManagedRecovery
}

// nativeResourceOwner is the one host-lifetime native capability. Its bundle
// is immutable after publication; callers capture that bundle for a route.
type nativeResourceOwner struct {
	mu                sync.RWMutex
	bundle            *nativeResourceBundle
	bundles           map[string]*nativeResourceBundle
	routes            map[string]*nativeResourceBundle
	config            *config.Authority
	closed            bool
	managedHomeRoot   string
	baseEnv           []string
	nativeEnvironment func() ([]string, error)
	credentials       *credentialauthority.Authority
	log               *slog.Logger
}

func newNativeResourceOwner(options Options, credentials *credentialauthority.Authority, log *slog.Logger) *nativeResourceOwner {
	return &nativeResourceOwner{
		bundles: make(map[string]*nativeResourceBundle), routes: make(map[string]*nativeResourceBundle), config: options.Config,
		managedHomeRoot: filepath.Clean(options.ManagedHomeRoot),
		baseEnv:         append([]string(nil), options.BaseEnv...), nativeEnvironment: options.NativeEnvironment,
		credentials: credentials, log: log,
	}
}

func (o *nativeResourceOwner) NativeExecutable() string {
	paths := o.executables()
	if len(paths) == 1 {
		return paths[0]
	}
	return ""
}

func (o *nativeResourceOwner) ensure(ctx context.Context, executable string) (*nativeResourceBundle, error) {
	return o.ensureInstallation(ctx, providerconfig.CodexInstallationForPath(executable))
}

func (o *nativeResourceOwner) ensureInstallation(ctx context.Context, installation providerconfig.NativeInstallation) (*nativeResourceBundle, error) {
	if o == nil || ctx == nil || ctx.Err() != nil {
		return nil, nativeResourceFailure("native_resources_unavailable")
	}
	resolve := func() (string, error) {
		search := resolveCodexInstallation(installation, o.log, "native-resource")
		if search.Path == "" {
			return "", nativeResourceFailure("binary_unavailable")
		}
		return search.Path, nil
	}
	executable, err := resolve()
	if err != nil {
		return nil, o.refusal(installation.Path, "binary_unavailable")
	}
	if !filepath.IsAbs(executable) || executable == "." {
		return nil, o.refusal(executable, "binary_unavailable")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, o.refusal(executable, "native_resources_cancelled")
	}
	if o.closed {
		return nil, o.refusal(executable, "native_resources_closed")
	}
	if !filepath.IsAbs(o.managedHomeRoot) {
		return nil, o.refusal(executable, "native_home_root_unavailable")
	}
	env := append([]string(nil), o.baseEnv...)
	if o.nativeEnvironment != nil {
		var err error
		env, err = o.nativeEnvironment()
		if err != nil {
			return nil, o.refusal(executable, "native_environment_unavailable")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, o.refusal(executable, "native_resources_cancelled")
	}
	homes, err := managedhome.New(o.managedHomeRoot, o.log)
	if err != nil {
		return nil, o.refusal(executable, "native_home_unavailable")
	}
	launcher, err := managedprocess.New(managedprocess.Options{Binary: executable, ResolveBinary: resolve, BaseEnv: env, ClientVersion: "gormlin-managed", Logger: o.log})
	if err != nil {
		cause := "native_launcher_unavailable"
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Source == "provider.codex.managed" {
			switch typed.UnderlyingCause.Type {
			case "binary_unavailable":
				cause = "binary_unavailable"
			case "environment_invalid", "environment_incomplete", "explicit_options_required":
				cause = "native_environment_unavailable"
			}
		}
		return nil, o.refusal(executable, cause)
	}
	key := installation.Kind + "\x00" + installation.Path + "\x00" + launcher.Fingerprint()
	if existing := o.bundles[key]; existing != nil {
		return existing, nil
	}
	broker, err := managedbroker.New(launcher, o.log)
	if err != nil {
		return nil, o.refusal(executable, "native_broker_unavailable")
	}
	recovery, err := codex.NewManagedRecovery(codex.ManagedRecoveryOptions{
		Credentials: o.credentials, Homes: homes, Coordinator: broker, Logger: o.log,
	})
	if err != nil {
		_ = broker.Close(context.Background())
		return nil, o.refusal(executable, "native_recovery_unavailable")
	}
	if err := ctx.Err(); err != nil {
		_ = broker.Close(context.Background())
		return nil, o.refusal(executable, "native_resources_cancelled")
	}
	bundle := &nativeResourceBundle{executable: executable, homes: homes, launcher: launcher, broker: broker, recovery: recovery}
	o.bundle = bundle
	if o.bundles == nil {
		o.bundles = make(map[string]*nativeResourceBundle)
	}
	o.bundles[key] = bundle
	if o.log != nil {
		o.log.Info("native resources prepared", "module", "providerhost", "receipt", true, "executable", executable, "cause_type", "prepared")
	}
	return bundle, nil
}

func (o *nativeResourceOwner) close(ctx context.Context) error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return nil
	}
	o.closed = true
	bundles := o.bundles
	if len(bundles) == 0 && o.bundle != nil {
		bundles = map[string]*nativeResourceBundle{"legacy": o.bundle}
	}
	o.bundles, o.routes, o.bundle = nil, nil, nil
	o.mu.Unlock()
	var result error
	for _, bundle := range bundles {
		if bundle != nil && bundle.broker != nil {
			result = errors.Join(result, bundle.broker.Close(ctx))
		}
	}
	if o.log != nil {
		if result != nil {
			o.log.Warn("native resource close unconfirmed", "module", "providerhost", "receipt", true, "resource_count", len(bundles), "cause_type", "close_unconfirmed")
		} else {
			o.log.Info("native resources closed", "module", "providerhost", "receipt", true, "resource_count", len(bundles), "cause_type", "closed")
		}
	}
	return result
}

func nativeRouteKey(route string, generation int) string {
	return route + "\x00" + strconv.Itoa(generation)
}

func (o *nativeResourceOwner) rememberRoute(route string, generation int, bundle *nativeResourceBundle) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	if o.routes == nil {
		o.routes = make(map[string]*nativeResourceBundle)
	}
	o.routes[nativeRouteKey(route, generation)] = bundle
}

func (o *nativeResourceOwner) refusal(executable, cause string) error {
	if o != nil && o.log != nil {
		o.log.Warn("native resources refused", "module", "providerhost", "receipt", true, "executable", executable, "cause_type", cause)
	}
	return nativeResourceFailure(cause)
}

func bundleExecutable(bundle *nativeResourceBundle) string {
	if bundle == nil {
		return ""
	}
	return bundle.executable
}

func nativeResourceFailure(cause string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention, Message: "The selected native provider resources are unavailable.", UnderlyingCause: seam.UnderlyingCause{Source: "providerhost.native-resources", Type: cause}}
}
