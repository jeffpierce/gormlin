package message

import "github.com/jeffpierce/gormlin/internal/seam"

// Actual runtime renewal never replaces original acceptance coordinates. The
// last possible effect is retained separately from an acquired pending runtime.
type policyRuntimeSelection struct {
	Binding               seam.BindingCoordinate     `json:"binding"`
	RouteModel            *seam.RouteModelCoordinate `json:"route_model,omitempty"`
	ConfigRevision        seam.ConfigRevision        `json:"config_revision"`
	CredentialReferenceID seam.CredentialReferenceID `json:"credential_reference_id"`
	CredentialGeneration  int64                      `json:"credential_generation"`
}

func policyCurrentBinding(job *dispatchJob) seam.BindingCoordinate {
	if job.policyRuntime != nil {
		return job.policyRuntime.Binding
	}
	return job.binding
}

func policyCurrentRouteModel(job *dispatchJob) *seam.RouteModelCoordinate {
	if job.policyRuntime != nil {
		return seam.CloneRouteModelCoordinate(job.policyRuntime.RouteModel)
	}
	return seam.CloneRouteModelCoordinate(job.routeModel)
}

func policyActualBinding(job *dispatchJob, fallback *seam.BindingCoordinate) *seam.BindingCoordinate {
	if fallback == nil {
		return nil
	}
	actual := *fallback
	if job.policyLastEffect != nil {
		actual = job.policyLastEffect.Binding
	}
	return &actual
}

func policyActualRouteModel(job *dispatchJob, actual *seam.BindingCoordinate) *seam.RouteModelCoordinate {
	if actual == nil {
		return nil
	}
	if job.policyLastEffect != nil && job.policyLastEffect.Binding == *actual {
		return seam.CloneRouteModelCoordinate(job.policyLastEffect.RouteModel)
	}
	if job.policyRuntime != nil && job.policyRuntime.Binding == *actual {
		return seam.CloneRouteModelCoordinate(job.policyRuntime.RouteModel)
	}
	return seam.CloneRouteModelCoordinate(job.routeModel)
}

func rememberPolicyEffect(job *dispatchJob, handle seam.CredentialHandle) {
	revision := job.op.configRevision
	if job.policyRuntime != nil {
		revision = job.policyRuntime.ConfigRevision
	}
	job.policyLastEffect = &policyRuntimeSelection{Binding: policyCurrentBinding(job),
		RouteModel: policyCurrentRouteModel(job), ConfigRevision: revision}
	if handle != nil {
		job.policyLastEffect.CredentialReferenceID = handle.ReferenceID()
		job.policyLastEffect.CredentialGeneration = handle.Generation()
	}
}
