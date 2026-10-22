package message

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A still-valid accepted lease keeps its exact destination/settings. If that
// credential has expired, lease the current same selection and qualify it against
// original configuration before adoption. Neither route is a fallback selection.
func (a *Authority) renewPolicyRuntime(ctx context.Context, job *dispatchJob, req *seam.DispatchRequest) error {
	if job.provider.resolver != nil {
		if handle, err := job.provider.resolver.Resolve(ctx); err == nil && handle != nil {
			req.Credential, req.Binding, req.RouteModel = handle, policyCurrentBinding(job), policyCurrentRouteModel(job)
			if job.policyRuntimeControl != nil {
				req.Continuation = job.policyRuntimeControl
			}
			return nil
		}
	}
	revision, err := a.acceptanceRevision(ctx)
	if err != nil {
		return err
	}
	var binding seam.BindingCoordinate
	var provider providerSnapshot
	var route *seam.RouteModelCoordinate
	var failure *seam.TypedError
	if job.cmd.RouteModel != nil {
		binding, provider, route, failure = a.selectRouteModelProvider(ctx, revision, job.cmd)
		if route != nil {
			revision = seam.ConfigRevisionInt(int64(route.ConfigurationRevision))
		}
	} else {
		binding, provider, failure = a.selectProvider(ctx, revision, job.cmd)
	}
	if failure != nil {
		return *failure
	}
	adopted := false
	defer func() {
		if !adopted {
			provider.release()
		}
	}()
	if provider.resolver == nil || provider.adapter == nil {
		return errors.New("message: selected policy continuation runtime is incomplete")
	}
	handle, err := provider.resolver.Resolve(ctx)
	if err != nil || handle == nil {
		if err == nil {
			err = errors.New("message: selected policy continuation credential is unavailable")
		}
		return err
	}
	candidate := *req
	candidate.Binding, candidate.RouteModel, candidate.Credential = binding, route, handle
	attr, err := a.makeUsageAttribution(ctx, job, candidate, provider, seam.NewOpaqueID())
	if err != nil {
		return err
	}
	qualifier, ok := a.store.(seam.PolicyProviderContinuationQualifier)
	if !ok {
		return errors.New("message: policy provider continuation qualification is unavailable")
	}
	if err = qualifier.QualifyPolicyProviderRuntime(ctx, attr, revision, provider.nativeHome); err != nil {
		return err
	}
	prior, priorRuntime := job.provider, job.policyRuntime
	job.provider = provider
	job.policyRuntime = &policyRuntimeSelection{Binding: binding, RouteModel: seam.CloneRouteModelCoordinate(route), ConfigRevision: revision}
	if candidate.Continuation != nil {
		pending := candidate.Continuation.Decision
		job.policyNativeDecision = &pending
		control, nativeFailure := a.continuationControl(ctx, job, candidate.History, handle, a.logWith(job.op.operationID, job.op.traceID))
		job.policyNativeDecision = nil
		if nativeFailure != nil {
			job.provider, job.policyRuntime = prior, priorRuntime
			return *nativeFailure
		}
		candidate.Continuation = control
	}
	*req = candidate
	job.policyRuntimeControl = candidate.Continuation
	adopted = true
	prior.release()
	a.logWith(job.op.operationID, job.op.traceID).Info("message: exact policy runtime renewed",
		"account_id", binding.AccountID, "route_instance_id", binding.RouteInstanceID, "route_generation", binding.RouteGeneration,
		"credential_reference_id", handle.ReferenceID(), "credential_generation", handle.Generation(),
		"accepted_config_revision", job.op.configRevision, "runtime_config_revision", revision, "provider_dispatch_attempted", false)
	return nil
}

func pendingPolicyNativeDecision(current, pending seam.ContinuationDecision) (seam.ContinuationDecision, error) {
	// Reason is a classifier explanation; all source/session/authorization facts
	// must agree before reconstructing callbacks for the exact retained decision.
	left, right := current, pending
	left.Reason, right.Reason = "", ""
	leftRaw, err := json.Marshal(left)
	if err != nil {
		return current, err
	}
	rightRaw, err := json.Marshal(right)
	if err != nil || string(leftRaw) != string(rightRaw) {
		return current, errors.New("message: pending native continuation differs from current qualified source")
	}
	return pending, nil
}
