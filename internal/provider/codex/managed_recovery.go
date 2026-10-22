package codex

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type HistoricalCredentialObserver interface {
	ObserveHistoricalRecovery(context.Context, credentialauthority.HistoricalRecoveryRequest) (credentialauthority.PreparedBindingView, error)
}

type ManagedRecoveryOptions struct {
	Credentials HistoricalCredentialObserver
	Homes       *managedhome.Manager
	Launcher    *managedprocess.Launcher
	Coordinator *managedbroker.Coordinator
	Logger      *slog.Logger
}

type ManagedRecovery struct {
	credentials HistoricalCredentialObserver
	homes       *managedhome.Manager
	broker      *managedbroker.Coordinator
	log         *slog.Logger
}

type managedRecoveryProvider struct {
	owner     *ManagedRecovery
	attempt   seam.SavedProviderAttempt
	affinity  seam.NativeHomeAffinity
	home      *managedhome.Home
	admission managedprocess.Admission
	log       *slog.Logger
}

func NewManagedRecovery(options ManagedRecoveryOptions) (*ManagedRecovery, error) {
	if options.Credentials == nil || options.Homes == nil || (options.Coordinator == nil && options.Launcher == nil) {
		return nil, managedFailure("managed_recovery_dependencies_missing")
	}
	log := options.Logger
	if log == nil {
		log = slog.Default()
	}
	broker := options.Coordinator
	if broker == nil {
		var err error
		broker, err = managedbroker.New(options.Launcher, log)
		if err != nil {
			return nil, err
		}
	}
	return &ManagedRecovery{credentials: options.Credentials, homes: options.Homes, broker: broker, log: log}, nil
}

func (r *ManagedRecovery) ResolveRecovery(ctx context.Context, attempt seam.SavedProviderAttempt) (seam.ManagedRecoveryResolution, error) {
	if r == nil || r.credentials == nil || r.homes == nil || r.broker == nil {
		return seam.ManagedRecoveryResolution{}, managedFailure("managed_recovery_dependencies_missing")
	}
	if err := validateManagedAttempt(attempt); err != nil {
		return seam.ManagedRecoveryResolution{}, err
	}
	affinity := attempt.Authority.NativeHome
	home, err := r.homes.OpenExisting(ctx, affinity)
	if err != nil {
		return seam.ManagedRecoveryResolution{}, err
	}
	view, err := r.credentials.ObserveHistoricalRecovery(ctx, credentialauthority.HistoricalRecoveryRequest{
		Authority: *attempt.Authority, CredentialSource: attempt.Decision.CredentialSource,
	})
	if err != nil {
		if typed, ok := managedTypedFailure(err); ok {
			return seam.ManagedRecoveryResolution{}, &typed
		}
		return seam.ManagedRecoveryResolution{}, managedFailure("historical_credential_admission_failed")
	}
	if !managedHistoricalViewMatches(view, attempt, affinity) {
		return seam.ManagedRecoveryResolution{}, managedFailure("historical_credential_admission_mismatch")
	}
	credential, ok := view.Credential.(seam.CodexProtocolCredential)
	if !ok || credential == nil {
		return seam.ManagedRecoveryResolution{}, managedFailure("historical_credential_not_captured")
	}
	admission := managedprocess.Admission{AccountID: affinity.AccountID, Binding: clonePreparedBinding(view)}
	provider := &managedRecoveryProvider{
		owner: r, attempt: cloneManagedAttempt(attempt), affinity: affinity, home: home,
		admission: admission, log: r.log,
	}
	return seam.ManagedRecoveryResolution{Credential: credential, Provider: provider}, nil
}

func validateManagedAttempt(attempt seam.SavedProviderAttempt) error {
	if attempt.Authority == nil {
		return managedFailure("historical_authority_missing")
	}
	authority := attempt.Authority
	affinity := authority.NativeHome
	if affinity.Validate() != nil || authority.Binding.AccountID != affinity.AccountID ||
		authority.Binding.RouteTypeID != managedRouteTypeID ||
		authority.Binding.RouteGeneration <= 0 ||
		authority.Binding.ExecutionMode != seam.ExecutionModeNativeAgent ||
		!managedAttemptSelectionValid(authority) || authority.Binding.RouteInstanceID == "" ||
		authority.Binding.VendorModelID == "" {
		return managedFailure("historical_binding_invalid")
	}
	if authority.OperationID == "" || authority.OperationID != attempt.OperationID ||
		(authority.RouteModel != nil && (attempt.Command == nil || attempt.Command.RouteModel == nil || *attempt.Command.RouteModel != authority.RouteModel.RouteModelIntent)) ||
		authority.CredentialReferenceID == "" || authority.CredentialGeneration <= 0 ||
		attempt.Decision.CredentialSource == "" ||
		attempt.Decision.NativeHome != affinity ||
		attempt.Session.ProviderSessionID == "" || attempt.Session.ProviderTurnID == "" {
		return managedFailure("historical_coordinates_mismatch")
	}
	return nil
}
func managedAttemptSelectionValid(authority *seam.AttemptAuthority) bool {
	if authority.RouteModel == nil {
		return authority.Binding.ModelBindingID != ""
	}
	return authority.Binding.ModelBindingID == "" &&
		authority.RouteModel.RouteModelIntent.Complete() &&
		authority.RouteModel.ProvenanceValid() &&
		authority.RouteModel.BindingProjection() == authority.Binding &&
		authority.RouteModel.CredentialReference == authority.CredentialReferenceID &&
		authority.RouteModel.CredentialGeneration == authority.CredentialGeneration
}

func managedHistoricalViewMatches(view credentialauthority.PreparedBindingView, attempt seam.SavedProviderAttempt, affinity seam.NativeHomeAffinity) bool {
	credential, ok := view.Credential.(seam.CodexProtocolCredential)
	if !ok || credential == nil || view.CredentialReference != attempt.Authority.CredentialReferenceID ||
		view.CredentialGeneration != attempt.Authority.CredentialGeneration ||
		view.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth ||
		credential.ReferenceID() != view.CredentialReference ||
		credential.Generation() != view.CredentialGeneration ||
		credential.AuthClass() != seam.AuthClassSubscriptionOAuth ||
		credential.SourceIdentity() != attempt.Decision.CredentialSource {
		return false
	}
	return credential.SourceIdentity() != ""
}

func (p *managedRecoveryProvider) validCall(attempt seam.SavedProviderAttempt, credential seam.CredentialHandle) bool {
	if p == nil || p.owner == nil || !sameManagedAttempt(attempt, p.attempt) {
		return false
	}
	return managedCredentialMatchesRequest(credential, p.admission.Binding, p.affinity)
}

func sameManagedAttempt(got, want seam.SavedProviderAttempt) bool {
	if got.OperationID != want.OperationID || got.ConversationID != want.ConversationID ||
		got.AcceptedHead != want.AcceptedHead || got.State != want.State ||
		got.LocalOutcome != want.LocalOutcome || !sameProviderSession(got.Session, want.Session) {
		return false
	}
	if !sameAttemptAuthority(got.Authority, want.Authority) {
		return false
	}
	if got.Decision.NativeHome != want.Decision.NativeHome ||
		got.Decision.CredentialSource != want.Decision.CredentialSource ||
		got.Decision.SourceHead != want.Decision.SourceHead ||
		got.Decision.SourceGeneration != want.Decision.SourceGeneration ||
		got.Decision.SourceReceipt != want.Decision.SourceReceipt ||
		got.Decision.Mode != want.Decision.Mode {
		return false
	}
	return sameProviderSessionPointer(got.Decision.Session, want.Decision.Session)
}

func sameAttemptAuthority(left, right *seam.AttemptAuthority) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.NativeHome == right.NativeHome && left.OperationID == right.OperationID &&
		left.TraceID == right.TraceID && left.ReceiptID == right.ReceiptID &&
		left.Binding == right.Binding && left.CredentialReferenceID == right.CredentialReferenceID &&
		left.CredentialGeneration == right.CredentialGeneration && left.AcceptedAt.Equal(right.AcceptedAt) &&
		sameManagedRouteModel(left.RouteModel, right.RouteModel)
}

func sameManagedRouteModel(left, right *seam.RouteModelCoordinate) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func sameProviderSessionPointer(left, right *seam.ProviderSession) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return sameProviderSession(*left, *right)
}

func sameProviderSession(left, right seam.ProviderSession) bool {
	if left.ProviderSessionID != right.ProviderSessionID || left.ProviderTurnID != right.ProviderTurnID {
		return false
	}
	if left.ProviderGeneration == nil || right.ProviderGeneration == nil {
		return left.ProviderGeneration == nil && right.ProviderGeneration == nil
	}
	return *left.ProviderGeneration == *right.ProviderGeneration
}

func cloneManagedAttempt(in seam.SavedProviderAttempt) seam.SavedProviderAttempt {
	out := in
	if in.Authority != nil {
		value := *in.Authority
		if in.Authority.RouteModel != nil {
			coordinate := *in.Authority.RouteModel
			value.RouteModel = &coordinate
		}
		out.Authority = &value
	}
	if in.Decision.Session != nil {
		value := *in.Decision.Session
		if in.Decision.Session.ProviderGeneration != nil {
			generation := *in.Decision.Session.ProviderGeneration
			value.ProviderGeneration = &generation
		}
		out.Decision.Session = &value
	}
	if in.Session.ProviderGeneration != nil {
		generation := *in.Session.ProviderGeneration
		out.Session.ProviderGeneration = &generation
	}
	if in.Command != nil {
		value := *in.Command
		if in.Command.Origin != nil {
			origin := *in.Command.Origin
			value.Origin = &origin
		}
		if in.Command.PolicyReference != nil {
			policy := *in.Command.PolicyReference
			value.PolicyReference = &policy
		}
		out.Command = &value
	}
	return out
}

func (p *managedRecoveryProvider) open(ctx context.Context, purpose managedhome.Purpose) (*managedTransport, error) {
	ctx = managedprocess.WithDispatchIdentity(ctx, string(p.attempt.OperationID), string(p.attempt.Authority.TraceID))
	process, err := p.owner.broker.Acquire(ctx, managedbroker.Spec{Home: p.home, Admission: p.admission, Binding: p.attempt.Authority.Binding, RouteModel: p.attempt.Authority.RouteModel, OperationID: string(p.attempt.OperationID), TraceID: string(p.attempt.Authority.TraceID), Kind: purpose, ThreadID: p.attempt.Session.ProviderSessionID, TurnID: p.attempt.Session.ProviderTurnID})
	if err != nil {
		return nil, err
	}
	p.log.Info("managed Codex recovery process ready",
		"module", "provider.codex.managed-recovery", "operation_id", p.attempt.OperationID,
		"trace_id", p.attempt.Authority.TraceID, "home_id", p.affinity.HomeID,
		"credential_generation", p.admission.Binding.CredentialGeneration,
		"pid", process.PID(), "purpose", purpose)
	return newManagedTransport(process, p.log), nil
}

func (p *managedRecoveryProvider) Inspect(ctx context.Context, attempt seam.SavedProviderAttempt, credential seam.CredentialHandle) (out seam.RecoveryObservation) {
	out = p.initialObservation()
	if !p.validCall(attempt, credential) {
		out.Reason = "managed_recovery_coordinates_mismatch"
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	transport, err := p.open(ctx, managedhome.PurposeInspect)
	if err != nil {
		out.Reason = "managed_inspection_open_failed"
		return out
	}
	defer func() { cleanupObservation(&out, transport.Close()) }()
	return p.inspect(ctx, transport, out)
}

func (p *managedRecoveryProvider) initialObservation() seam.RecoveryObservation {
	return seam.RecoveryObservation{
		NativeHome: p.affinity, ThreadID: p.attempt.Session.ProviderSessionID,
		TurnID: p.attempt.Session.ProviderTurnID, State: "unknown",
		CredentialSource: p.attempt.Decision.CredentialSource,
	}
}

func (p *managedRecoveryProvider) inspect(ctx context.Context, transport Transport, observation seam.RecoveryObservation) seam.RecoveryObservation {
	inspector := &RecoveryInspector{log: p.log}
	return inspector.inspectConnected(ctx, transport, observation)
}

func cleanupObservation(observation *seam.RecoveryObservation, err error) {
	if err != nil {
		observation.Qualified = false
		observation.Reason = "cleanup_uncertain"
	}
}

var _ seam.ManagedRecoveryProvider = (*managedRecoveryProvider)(nil)
var _ seam.ManagedRecoveryResolver = (*ManagedRecovery)(nil)
