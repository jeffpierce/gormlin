package codex

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const managedRouteTypeID seam.OpaqueID = "RT-OPENAI-SUBSCRIPTION-APPSERVER"

// ManagedAdapter admits an operation-owned participant to the exact route broker.
var _ seam.ProviderAdapter = (*ManagedAdapter)(nil)
var _ seam.NativeHomeProvider = (*ManagedAdapter)(nil)

type ManagedAdapter struct {
	binding    seam.BindingCoordinate
	routeModel bool
	home       *managedhome.Home
	affinity   seam.NativeHomeAffinity
	broker     *managedbroker.Coordinator
	admission  managedprocess.Admission
	log        *slog.Logger
}

func NewManaged(binding seam.BindingCoordinate, home *managedhome.Home, launcher *managedprocess.Launcher, admission managedprocess.Admission, log *slog.Logger) (*ManagedAdapter, error) {
	broker, err := managedbroker.New(launcher, log)
	if err != nil {
		return nil, err
	}
	return NewManagedWithBroker(binding, home, broker, admission, log)
}

// NewManagedWithBroker is the shared product composition; NewManaged is isolated.
func NewManagedWithBroker(binding seam.BindingCoordinate, home *managedhome.Home, broker *managedbroker.Coordinator, admission managedprocess.Admission, log *slog.Logger) (*ManagedAdapter, error) {
	return newManagedWithBroker(binding, home, broker, admission, log, false)
}

// NewManagedRouteModelWithBroker prepares an unbound native model choice. The
// caller supplies the exact accepted observation with each dispatch request.
func NewManagedRouteModelWithBroker(binding seam.BindingCoordinate, home *managedhome.Home, broker *managedbroker.Coordinator, admission managedprocess.Admission, log *slog.Logger) (*ManagedAdapter, error) {
	return newManagedWithBroker(binding, home, broker, admission, log, true)
}

func newManagedWithBroker(binding seam.BindingCoordinate, home *managedhome.Home, broker *managedbroker.Coordinator, admission managedprocess.Admission, log *slog.Logger, routeModel bool) (*ManagedAdapter, error) {
	if log == nil {
		log = slog.Default()
	}
	if home == nil || broker == nil {
		return nil, managedFailure("managed_dependencies_missing")
	}
	if (!routeModel && !managedBindingValid(binding)) ||
		(routeModel && (binding.ModelBindingID != "" || binding.AccountID == "" ||
			binding.RouteInstanceID == "" || binding.RouteTypeID != managedRouteTypeID ||
			binding.RouteGeneration <= 0 || binding.VendorModelID == "" ||
			binding.ExecutionMode != seam.ExecutionModeNativeAgent)) {
		return nil, managedFailure("managed_binding_invalid")
	}
	affinity := home.Affinity()
	if affinity.Validate() != nil || binding.AccountID != affinity.AccountID || admission.AccountID != binding.AccountID {
		return nil, managedFailure("managed_binding_home_mismatch")
	}
	if !managedCredentialMatches(admission.Binding, affinity) {
		return nil, managedFailure("managed_admission_mismatch")
	}
	admission.Binding = clonePreparedBinding(admission.Binding)
	return &ManagedAdapter{
		binding: binding, routeModel: routeModel, home: home, affinity: affinity, broker: broker,
		admission: admission, log: log,
	}, nil
}

func (a *ManagedAdapter) BindingID() seam.OpaqueID {
	if a == nil {
		return ""
	}
	return a.binding.ModelBindingID
}

// SupportsImageInput is propagated through the production managed wrapper;
// its inner adapter encodes host-hydrated image inputs for the app-server.
func (*ManagedAdapter) SupportsImageInput() bool { return true }

func (a *ManagedAdapter) NativeHomeAffinity() seam.NativeHomeAffinity {
	if a == nil {
		return seam.NativeHomeAffinity{}
	}
	return a.affinity
}

func (a *ManagedAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if a == nil || ctx == nil || ctx.Err() != nil {
		return managedPreflightOutcome(managedFailure("managed_dispatch_context_invalid"))
	}
	if req.Binding != a.binding || req.Continuation == nil ||
		(a.routeModel && (req.RouteModel == nil || !req.RouteModel.RouteModelIntent.Complete() ||
			!req.RouteModel.ProvenanceValid() || req.RouteModel.BindingProjection() != a.binding)) ||
		(!a.routeModel && req.RouteModel != nil) {
		return managedPreflightOutcome(managedFailure("managed_request_binding_mismatch"))
	}
	decisionHome := req.Continuation.Decision.NativeHome
	if decisionHome.Validate() != nil || decisionHome != a.affinity {
		return managedPreflightOutcome(managedFailure("managed_continuation_home_mismatch"))
	}
	if !managedCredentialMatchesRequest(req.Credential, a.admission.Binding, a.affinity) {
		return managedPreflightOutcome(managedFailure("managed_request_credential_mismatch"))
	}
	a.log.Info("managed Codex dispatch opening",
		"module", "provider.codex.managed", "operation_id", string(req.Command.OperationID),
		"trace_id", string(req.Command.TraceID), "binding_id", string(a.binding.ModelBindingID),
		"route_generation", a.binding.RouteGeneration, "home_id", a.affinity.HomeID,
		"credential_generation", a.admission.Binding.CredentialGeneration)
	ctx = managedprocess.WithDispatchIdentity(ctx, string(req.Command.OperationID), string(req.Command.TraceID))
	lateUsage := managedLateUsage(req.UsageObserver)
	process, err := a.broker.Acquire(ctx, managedbroker.Spec{Home: a.home, Admission: a.admission, Binding: a.binding, RouteModel: req.RouteModel, OperationID: string(req.Command.OperationID), TraceID: string(req.Command.TraceID), Kind: managedhome.PurposeDispatch, ObserveLateUsage: lateUsage})
	if err != nil {
		return managedPreflightOutcome(err)
	}
	a.log.Info("managed Codex dispatch process ready",
		"module", "provider.codex.managed", "operation_id", string(req.Command.OperationID),
		"trace_id", string(req.Command.TraceID), "binding_id", string(a.binding.ModelBindingID),
		"route_generation", a.binding.RouteGeneration, "home_id", a.affinity.HomeID,
		"credential_generation", a.admission.Binding.CredentialGeneration, "pid", process.PID())
	transport := newManagedTransport(process, a.log.With("operation_id", string(req.Command.OperationID),
		"trace_id", string(req.Command.TraceID), "config_revision", req.Command.ConfigRevision.String()), lateUsage)
	adapter := &Adapter{bindingID: a.binding.ModelBindingID, transport: transport, log: a.log, hostResources: process}
	adapter.windowTokens, adapter.windowSource = managedModelWindow(a.home.Path(), a.binding.VendorModelID)
	if req.LiveControl != nil {
		if _, ok := req.UsageObserver.(seam.NativeUsageTurnObserver); !ok {
			return managedPreflightOutcome(errors.Join(managedFailure("live_usage_identity_observer_missing"), transport.Close()))
		}
		live, liveErr := registerManagedLiveControl(ctx, req.LiveControl, process, transport)
		if liveErr != nil {
			return managedPreflightOutcome(errors.Join(liveErr, transport.Close()))
		}
		adapter.transport, adapter.nativeTurnQualified = live, live.qualify
		return adapter.dispatch(ctx, req, sink, live, true)
	}
	return adapter.dispatch(ctx, req, sink, transport, true)
}

func managedBindingValid(binding seam.BindingCoordinate) bool {
	return binding.ModelBindingID != "" && binding.AccountID != "" &&
		binding.RouteInstanceID != "" && binding.RouteTypeID == managedRouteTypeID &&
		binding.RouteGeneration > 0 && binding.VendorModelID != "" &&
		binding.ExecutionMode == seam.ExecutionModeNativeAgent
}

func clonePreparedBinding(view credentialauthority.PreparedBindingView) credentialauthority.PreparedBindingView {
	copyView := view
	if view.CredentialExpiresAt != nil {
		expiry := *view.CredentialExpiresAt
		copyView.CredentialExpiresAt = &expiry
	}
	return copyView
}

func managedCredentialMatches(view credentialauthority.PreparedBindingView, affinity seam.NativeHomeAffinity) bool {
	credential, ok := view.Credential.(seam.CodexProtocolCredential)
	if !ok || credential == nil || view.CredentialReference == "" || view.CredentialGeneration <= 0 ||
		view.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth || affinity.Validate() != nil {
		return false
	}
	return credential.ReferenceID() == view.CredentialReference &&
		credential.Generation() == view.CredentialGeneration &&
		credential.AuthClass() == seam.AuthClassSubscriptionOAuth &&
		credential.SourceIdentity() != ""
}

func managedCredentialMatchesRequest(handle seam.CredentialHandle, view credentialauthority.PreparedBindingView, affinity seam.NativeHomeAffinity) bool {
	request, ok := handle.(seam.CodexProtocolCredential)
	if !ok || request == nil || !managedCredentialMatches(view, affinity) {
		return false
	}
	expected, ok := view.Credential.(seam.CodexProtocolCredential)
	if !ok || expected == nil {
		return false
	}
	return request.ReferenceID() == view.CredentialReference &&
		request.Generation() == view.CredentialGeneration &&
		request.AuthClass() == view.ExpectedAuthClass &&
		request.SourceIdentity() == expected.SourceIdentity()
}

func managedPreflightOutcome(err error) (seam.DispatchOutcome, error) {
	started := false
	out := seam.DispatchOutcome{Started: &started}
	if typed, ok := managedTypedFailure(err); ok {
		out.Failure = &typed
	}
	return out, err
}

func managedTypedFailure(err error) (seam.TypedError, bool) {
	var value seam.TypedError
	if errors.As(err, &value) {
		return value, true
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return seam.TypedError{}, false
}

func managedFailure(reason string) *seam.TypedError {
	if reason == "" || len(reason) > 64 || strings.IndexByte(reason, 0) >= 0 {
		reason = "managed_dispatch_failure"
	}
	return &seam.TypedError{
		Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseProvider,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         "The selected managed Codex dispatch could not complete. No alternate credential or native home was selected.",
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.managed-dispatch", Type: reason},
	}
}

func managedUnsafeFailure() *seam.TypedError {
	return &seam.TypedError{
		Code: seam.CodeUnsafeRetry, Phase: seam.PhaseTransport,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
		Message: "The managed Codex turn may have reached the provider, and its saved output may be partial. Gormlin will not replay it automatically; a new message can continue from the saved conversation.",
		UnderlyingCause: seam.UnderlyingCause{
			Source: "provider.codex.managed-dispatch", Type: "cleanup_or_output_unconfirmed",
		},
	}
}
