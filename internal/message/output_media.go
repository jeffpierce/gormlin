package message

import (
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachOutputMedia gives one provider call its model-media store and the
// host-authored truth about image output, decided with the exact adapter that
// will run it (after any policy or admission swap). Context preparation never
// makes images and gets neither.
func (a *Authority) attachOutputMedia(job *dispatchJob, adapter seam.ProviderAdapter, req *seam.DispatchRequest) {
	if req.Purpose == seam.PurposeContextCompaction || req.Purpose == seam.PurposeMCPSampling {
		req.ModelMedia, req.OutputMediaInstructions = nil, ""
		return
	}
	req.ModelMedia = a.generatedMediaStore(job)
	capability := outputMediaFor(adapter, *req)
	req.OutputMediaInstructions = provider.OutputMediaInstructions(capability)
	decision := string(capability.Images) + "|" + capability.Reason + "|" + capability.Generator
	if decision == job.outputMediaDecision {
		return
	}
	job.outputMediaDecision = decision
	log := a.logWith(job.op.operationID, job.op.traceID)
	attrs := []any{"receipt", true, "decision_point", "output_media", "state", capability.Images,
		"reason", capability.Reason, "generator", capability.Generator, "account_id", req.Binding.AccountID,
		"route_type_id", req.Binding.RouteTypeID, "model", req.Binding.VendorModelID,
		"instructions_bytes", len(req.OutputMediaInstructions), "media_store", a.mediaObjects != nil}
	if capability.Images == seam.OutputImagesOffForAccount {
		log.Info("message: image output off for this account; the model is told the Admin path", attrs...)
		return
	}
	log.Info("message: image output capability", attrs...)
}

// outputMediaFor reads the optional adapter capability. An adapter that does
// not declare one has no image output: the model is told so, never left to
// guess or invent.
func outputMediaFor(adapter seam.ProviderAdapter, req seam.DispatchRequest) seam.OutputMediaCapability {
	if reporter, ok := adapter.(seam.OutputMediaReporter); ok {
		return reporter.OutputMediaFor(req)
	}
	return seam.OutputMediaCapability{Images: seam.OutputImagesRouteUnsupported, Reason: "adapter_declares_no_image_output"}
}
