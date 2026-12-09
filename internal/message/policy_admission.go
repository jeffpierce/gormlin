package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type policyBoundaryAdmission struct {
	attribution seam.UsageAttribution
	request     seam.DispatchRequest
	adapter     seam.ProviderAdapter
}

// admitProviderBoundary keeps the prepared pending request on this worker while
// a durable ceiling park waits. It never restarts context preparation or tools.
func (a *Authority) admitProviderBoundary(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter, prepared, canonical seam.DispatchRequest) (policyBoundaryAdmission, error) {
	var zero policyBoundaryAdmission
	writer, preparedSupported := a.usageStore.(seam.PolicyParkAdmissionWriter)
	if a.policyParks && !preparedSupported {
		return zero, errors.New("message: policy parks require prepared usage admission")
	}
	lastCause := ""
	for {
		if ctx.Err() != nil {
			if job.policyResume != nil {
				return zero, a.policyParkWaitCancellation(ctx, job)
			}
			return zero, ctx.Err()
		}
		if job.policyResume != nil {
			if err := a.renewPolicyRuntime(ctx, job, &prepared); err != nil {
				if err = a.waitPolicyDependency(ctx, job, job.policyResume.ParkID, err, &lastCause); err != nil {
					return zero, err
				}
				resume, waitErr := a.waitForPolicyPark(ctx, job, job.policyResume.ParkID)
				if waitErr != nil {
					return zero, waitErr
				}
				job.policyResume = resume
				continue
			}
			adapter = job.provider.adapter
		}
		selectedBillingLane := job.provider.metadata.BillingLaneID
		selectedRouteBillingLane := ""
		if prepared.RouteModel != nil && prepared.RouteModel.BillingLaneID != "" {
			selectedRouteBillingLane = string(prepared.RouteModel.BillingLaneID)
		}
		bindingChanged := job.httpRetryBinding != nil && !sameProviderRetryBinding(*job.httpRetryBinding, prepared.Binding)
		billingLaneChanged := !sameProviderRetryBillingLane(job.httpRetryBillingLane, selectedBillingLane, selectedRouteBillingLane)
		if bindingChanged || billingLaneChanged {
			a.logWith(job.op.operationID, job.op.traceID).Info("message: provider retry binding",
				"operation_id", job.op.operationID, "config_revision", job.op.configRevision,
				"decision", "reject_retry",
				"cause", "selected_account_payer_or_route_changed", "expected_account_id", job.httpRetryBinding.AccountID,
				"expected_billing_lane_id", job.httpRetryBillingLane, "expected_model_binding_id", job.httpRetryBinding.ModelBindingID,
				"expected_route_type_id", job.httpRetryBinding.RouteTypeID,
				"expected_route_instance_id", job.httpRetryBinding.RouteInstanceID,
				"expected_route_generation", job.httpRetryBinding.RouteGeneration,
				"expected_vendor_model_id", job.httpRetryBinding.VendorModelID,
				"expected_execution_mode", job.httpRetryBinding.ExecutionMode,
				"selected_account_id", prepared.Binding.AccountID,
				"selected_billing_lane_id", selectedBillingLane, "selected_route_model_billing_lane_id", selectedRouteBillingLane,
				"selected_model_binding_id", prepared.Binding.ModelBindingID, "selected_route_type_id", prepared.Binding.RouteTypeID,
				"selected_route_instance_id", prepared.Binding.RouteInstanceID, "selected_route_generation", prepared.Binding.RouteGeneration,
				"selected_vendor_model_id", prepared.Binding.VendorModelID, "selected_execution_mode", prepared.Binding.ExecutionMode)
			return zero, providerRetryBindingChanged()
		}
		id := job.nextUsageAttemptID
		if id == "" {
			id = seam.NewOpaqueID()
		} else {
			job.nextUsageAttemptID = ""
		}
		attr, err := a.makeUsageAttribution(ctx, job, prepared, job.provider, id)
		if err != nil {
			return zero, err
		}
		// A server's sampling request is never parked for a ruling: a ceiling
		// that holds it is the server's refusal (sampling.go).
		parks := a.policyParks && prepared.Purpose != seam.PurposeMCPSampling
		began, prepareTook := time.Now(), time.Duration(0)
		if parks {
			preparation, prepareErr := a.preparePolicyPark(job, id, prepared, canonical)
			if prepareErr != nil {
				return zero, prepareErr
			}
			preparation.Resume = job.policyResume
			preparation.Provider = policyProviderPreparation(job)
			prepareTook = time.Since(began)
			err = writer.BeginPreparedAttempt(ctx, attr, preparation)
		} else {
			err = a.usageStore.BeginAttempt(ctx, attr)
		}
		a.logUsageAttemptOpened(job, id, parks, len(canonical.History.Entries), prepareTook, time.Since(began), err)
		retained := err == nil || retainedPolicyAttempt(err)
		if cause := typedCauseType(err); cause == "policy_grant_consumption_unconfirmed" || cause == "policy_grant_replacement_unconfirmed" {
			// This is an uncertain single-use authorization write, not a
			// temporarily unavailable provider dependency. Never loop or reuse it.
			return zero, err
		}
		if retained {
			job.usageAttemptIDs = append(job.usageAttemptIDs, id)
		}
		if err == nil {
			if job.policyResume != nil {
				source := *job.policyResume
				job.policyProviderSource = &source
			}
			job.policyResume = nil
			return policyBoundaryAdmission{attribution: attr, request: prepared, adapter: adapter}, nil
		}
		if !parks {
			return zero, err
		}
		parkID := seam.OpaqueID("")
		if retained && reachedPolicyCeiling(err) {
			parkID = id
			job.policyResume = nil // Previous consent is consumed by this hold.
		} else if job.policyResume != nil && !retained {
			// No new attempt was retained. Keep exact pending consent available
			// while its dependency/source is reconciled; never claim dispatch.
			parkID = job.policyResume.ParkID
			if waitErr := a.waitPolicyDependency(ctx, job, parkID, err, &lastCause); waitErr != nil {
				return zero, waitErr
			}
		} else {
			return zero, err
		}
		resume, waitErr := a.waitForPolicyPark(ctx, job, parkID)
		if waitErr != nil {
			return zero, waitErr
		}
		job.policyResume = resume
	}
}

func sameProviderRetryBillingLane(expected, selectedMetadata, selectedRoute string) bool {
	return expected == "" || (expected == selectedMetadata && (selectedRoute == "" || expected == selectedRoute))
}

func sameProviderRetryBinding(expected, selected seam.BindingCoordinate) bool {
	return expected.ModelBindingID == selected.ModelBindingID && expected.AccountID == selected.AccountID &&
		expected.RouteTypeID == selected.RouteTypeID && expected.RouteInstanceID == selected.RouteInstanceID &&
		expected.RouteGeneration == selected.RouteGeneration &&
		expected.VendorModelID == selected.VendorModelID && expected.ExecutionMode == selected.ExecutionMode
}

func providerRetryBindingChanged() error {
	return seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         "Gormlin stopped retrying because the selected account, payer, or route changed during this turn. No request was sent to the changed destination.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.provider_retry", Type: "retry_binding_changed"}}
}

func retainedPolicyAttempt(err error) bool {
	var retained interface{ AttemptRetained() bool }
	return errors.As(err, &retained) && retained.AttemptRetained()
}

func reachedPolicyCeiling(err error) bool {
	typed, known := policyFailure(err)
	return known && (typed.Code == seam.CodeRequestLimit || typed.Code == seam.CodeTimeLimit || typed.Code == seam.CodeMoneyLimit)
}

func policyProviderPreparation(job *dispatchJob) *seam.PolicyProviderContinuation {
	if job.policyRuntime == nil {
		return nil
	}
	source := job.policyResume
	if source == nil {
		source = job.policyProviderSource
	}
	if source == nil {
		return nil
	}
	return &seam.PolicyProviderContinuation{SourceParkID: source.ParkID, RulingCommandID: source.RulingCommandID,
		ConfigurationRevision: job.policyRuntime.ConfigRevision, NativeHome: job.provider.nativeHome}
}

func (a *Authority) waitPolicyDependency(ctx context.Context, job *dispatchJob, parkID seam.OpaqueID, cause error, lastCause *string) error {
	category := typedCauseType(cause)
	if *lastCause != category {
		safeCause, _ := diag.RedactOperatorSummary(cause.Error())
		a.logWith(job.op.operationID, job.op.traceID).Warn("message: policy continuation dependency pending", "effect", "the parked turn waits and retries; no provider call is made",
			"park_id", parkID, "operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID, "decision_point", "policy_restore_dependency",
			"cause_type", category, "cause", safeCause, "provider_dispatch_attempted", false)
		*lastCause = category
	}
	a.mu.Lock()
	// This retries every second while the dependency is pending: push only when the operation was not already parked here.
	moved := job.op.policyParkID != parkID || !job.op.parked || job.op.executionActive
	job.op.policyParkID, job.op.parked, job.op.executionActive = parkID, true, false
	a.mu.Unlock()
	if moved {
		a.notifyWork(job.op.conversationID)
	}
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return a.policyParkWaitCancellation(ctx, job)
	case <-timer.C:
		return nil
	}
}
