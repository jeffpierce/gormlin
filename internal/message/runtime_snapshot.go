package message

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) selectProvider(ctx context.Context, revision seam.ConfigRevision, cmd seam.SendCommand) (seam.BindingCoordinate, providerSnapshot, *seam.TypedError) {
	if a.runtime == nil {
		binding, err := a.validate(ctx, cmd)
		if err != nil {
			return binding, providerSnapshot{}, err
		}
		return binding, a.captureProvider(binding), nil
	}
	if err := a.validateConversation(ctx, cmd); err != nil {
		return seam.BindingCoordinate{}, providerSnapshot{}, err
	}
	numeric, err := strconv.ParseUint(revision.String(), 10, 63)
	if err != nil || numeric == 0 || strconv.FormatUint(numeric, 10) != revision.String() {
		if a.log != nil {
			a.logWith(cmd.OperationID, cmd.TraceID).Debug("message: invalid observed runtime revision; acquiring active registry", "decision_point", "runtime_lease",
				"observed_config_revision", revision, "cause_type", "runtime_revision_invalid")
		}
		numeric = 0
	}
	lease, err := a.runtime.Acquire(ctx, numeric, cmd.ModelBindingID, cmd.ExecutionMode)
	if err != nil {
		cause := "runtime_admission_held"
		var runtimeErr *providerruntime.Error
		if errors.As(err, &runtimeErr) {
			cause = runtimeErr.Code
		}
		if errors.Is(err, context.Canceled) {
			cause = "runtime_admission_cancelled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			cause = "runtime_admission_timeout"
		}
		typed := runtimeAdmissionFailure(cause)
		if named := a.explainBinding(ctx, cause, cmd.ModelBindingID); named != nil {
			typed = *named
		}
		return seam.BindingCoordinate{}, providerSnapshot{}, &typed
	}
	snapshot := lease.Snapshot()
	handle := lease.Credential()
	provider := providerSnapshot{adapter: lease.Adapter(), credential: handle, nativeHome: snapshot.NativeHome,
		resolver: pinnedCredentialResolver{handle: handle, expiresAt: snapshot.CredentialExpiresAt},
		metadata: snapshot.Metadata, hasMetadata: true,
		releaseLease: func() { _ = lease.Release(context.Background()) },
	}
	return snapshot.Binding, provider, nil
}

func runtimeAdmissionFailure(cause string, details ...*providerruntime.Error) seam.TypedError {
	if cause == "ERR-RUNTIME-ROUTE-UNAVAILABLE" && len(details) > 0 && details[0] != nil {
		return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseValidation,
			Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
			Message: details[0].Message, UnderlyingCause: seam.UnderlyingCause{Source: "message.runtime", Type: details[0].Cause}}
	}
	code := seam.CodePolicyUnavailable
	switch cause {
	case "ERR-RUNTIME-BINDING-MISSING", "ERR-RUNTIME-MODE-MISMATCH":
		code = seam.CodeBindingMissing
	case "ERR-RUNTIME-CREDENTIAL-EXPIRED":
		code = seam.CodeCredentialUnavailable
	}
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         "Refresh provider settings and select an available model before sending.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.runtime", Type: cause},
	}
}

func (p providerSnapshot) release() {
	if p.releaseLease != nil {
		p.releaseLease()
	}
}

func (p providerSnapshot) acceptanceSnapshot() *seam.AcceptedProviderSnapshot {
	if p.credential == nil {
		return nil
	}
	return &seam.AcceptedProviderSnapshot{NativeHome: p.nativeHome, CredentialReferenceID: p.credential.ReferenceID(),
		CredentialGeneration: p.credential.Generation(), EffectiveAuthClass: p.credential.AuthClass(), Metadata: p.metadata}
}

type pinnedCredentialResolver struct {
	handle    seam.CredentialHandle
	expiresAt *time.Time
}

func (r pinnedCredentialResolver) Reference() seam.CredentialReferenceID {
	return r.handle.ReferenceID()
}
func (r pinnedCredentialResolver) Resolve(ctx context.Context) (seam.CredentialHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.expiresAt != nil && !r.expiresAt.After(time.Now()) {
		return nil, fmt.Errorf("accepted credential generation expired before dispatch")
	}
	return r.handle, nil
}
