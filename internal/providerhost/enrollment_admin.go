package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// EnrollmentAdmin owns the narrow provider-enrollment admission boundary. It
// retains only trusted authorities and never stores resolved credential handles.
type EnrollmentAdmin struct {
	db           *ledger.Ledger
	config       *config.Authority
	resources    *Resources
	log          *slog.Logger
	gate         chan struct{}
	operationsMu sync.Mutex
	operations   map[connectionKey]map[*connectionOperation]struct{}
}

func NewEnrollmentAdmin(db *ledger.Ledger, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderEnrollmentAdmin {
	if log == nil {
		log = slog.Default()
	}
	return &EnrollmentAdmin{db: db, config: authority, resources: resources, log: log, gate: make(chan struct{}, 1)}
}

func NewProviderRouteEnrollmentAdmin(db *ledger.Ledger, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderRouteEnrollmentAdmin {
	return NewEnrollmentAdmin(db, authority, resources, log).(*EnrollmentAdmin)
}

func (a *EnrollmentAdmin) EnrollProvider(ctx context.Context, request seam.ProviderEnrollment, endpoint seam.SurfaceEndpoint) (seam.ProviderEnrollmentReply, error) {
	var out seam.ProviderEnrollmentReply
	if ctx == nil || a == nil || a.db == nil || a.config == nil || a.resources == nil || a.resources.Activation == nil || a.resources.Runtime == nil || a.resources.Credentials == nil {
		return out, enrollmentError(seam.CodeRouteUnavailable, "enrollment_admin_unavailable")
	}
	if request.ExecutionMode == "" {
		request.ExecutionMode = seam.ExecutionModeOrdinary
	}
	if err := ValidateProviderEnrollment(request); err != nil {
		return out, err
	}
	if !endpointValid(endpoint) {
		return out, enrollmentError(seam.CodeProtocolUnqualified, "enrollment_endpoint_invalid")
	}
	commandCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	select {
	case a.gate <- struct{}{}:
		defer func() { <-a.gate }()
	case <-commandCtx.Done():
		return out, enrollmentError(seam.CodeCancelled, "enrollment_command_cancelled")
	}
	started := time.Now()
	digest := enrollmentRequestDigest(request, endpoint)
	command, found, err := a.readEnrollmentIntent(commandCtx, request, endpoint, digest)
	if err != nil {
		return out, err
	}
	if !found {
		a.log.Info("new provider binding-based enrollment refused", "module", "config", "command_id", request.CommandID,
			"route_id", request.RouteInstanceID, "cause", "binding_creation_retired")
		return out, retiredBindingCreation()
	}
	a.log.Info("provider enrollment command admitted", "module", "config", "receipt", true, "command_id", request.CommandID,
		"route_id", request.RouteInstanceID, "binding_id", request.ModelBindingID, "expected_revision", request.ExpectedRevision, "replayed_intent", found)
	receipt, applyErr := a.resources.Activation.ApplyProviders(commandCtx, command)
	if applyErr != nil {
		code, cause := enrollmentFailureCategory(applyErr)
		a.log.Warn("provider enrollment activation unconfirmed", "module", "config", "receipt", true, "command_id", request.CommandID, "cause", cause, "error_code", code, "elapsed_ms", time.Since(started).Milliseconds())
		if cause == "credential_refresh_required" {
			return out, enrollmentCredentialRefreshError()
		}
		if cause == "codex_executable_mismatch" || cause == "binary_unavailable" {
			return out, enrollmentError(seam.CodeRouteUnavailable, cause)
		}
		return out, enrollmentError(seam.CodeRouteUnavailable, "enrollment_activation_unconfirmed")
	}
	if receipt.CommandID != request.CommandID || receipt.Outcome != "applied" || receipt.ReceiptID == "" || receipt.ResultingRevision != request.ExpectedRevision+1 {
		return out, enrollmentError(seam.CodeRouteUnavailable, "enrollment_receipt_unconfirmed")
	}
	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(commandCtx), 5*time.Second)
	defer readCancel()
	topology, readErr := NewAdminReader(a.config, a.resources).ReadProviderTopology(readCtx)
	if readErr != nil {
		return out, enrollmentError(seam.CodeRouteUnavailable, "enrollment_readback_unavailable")
	}
	out = seam.ProviderEnrollmentReply{SchemaVersion: seam.ProviderEnrollmentSchema, CommandID: request.CommandID, ReceiptID: receipt.ReceiptID,
		ResultingRevision: receipt.ResultingRevision, AccountID: request.AccountID, RouteInstanceID: request.RouteInstanceID,
		ModelBindingID: request.ModelBindingID, CredentialReferenceID: request.CredentialReferenceID, Topology: topology}
	a.log.Info("provider enrollment command observed", "module", "config", "receipt", true, "command_id", request.CommandID,
		"receipt_id", receipt.ReceiptID, "resulting_revision", receipt.ResultingRevision, "current_revision", topology.ConfigRevision,
		"runtime_state", topology.RuntimeState, "elapsed_ms", time.Since(started).Milliseconds())
	return out, nil
}

func enrollmentCredentialRefreshError() error {
	const message = "The selected subscription account needs a credential refresh. Refresh it in the owning vendor app, then Retry same enrollment."
	return seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "provider-enrollment", Type: "credential_refresh_required", Message: message}}
}

func enrollmentFailureCategory(err error) (string, string) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return string(typed.Code), typed.UnderlyingCause.Type
	}
	return string(seam.CodeRouteUnavailable), "activation_error"
}

func (a *EnrollmentAdmin) requireActiveEnrollmentBase(ctx context.Context, expected uint64) error {
	topology, err := NewAdminReader(a.config, a.resources).ReadProviderTopology(ctx)
	if err != nil {
		return enrollmentError(seam.CodeRouteUnavailable, "enrollment_topology_unavailable")
	}
	if topology.ConfigRevision != expected || topology.RuntimeRevision != expected {
		return enrollmentError(seam.CodeConfigStale, "enrollment_revision_changed")
	}
	if topology.RuntimeState != seam.TopologyStateActive {
		return enrollmentError(seam.CodeRouteUnavailable, "enrollment_runtime_unavailable")
	}
	return nil
}
