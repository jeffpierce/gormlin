package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Selection describes the current activated binding, not a historical attempt.
// Diagnostics copies the binding and metadata together in one view without
// acquiring a credential or lease, so the pair is consistent. This is a read:
// a settings save racing it is not a reason to refuse it.
func (a *Authority) selectedUsageBinding(ctx context.Context, id seam.OpaqueID) (binding seam.BindingCoordinate, metadata seam.UsageBindingMetadata, failure error) {
	var runtimeRevision uint64
	defer func() {
		if failure == nil || a.log == nil {
			return
		}
		cause := "query_context_unavailable"
		var typed seam.TypedError
		if errors.As(failure, &typed) {
			cause = typed.UnderlyingCause.Type
		}
		a.log.Warn("usage selected binding unavailable", "effect", "usage for this selection cannot be attributed to a binding", "module", "usage", "model_binding_id", id,
			"runtime_revision", runtimeRevision, "cause_type", cause)
	}()
	if a.runtime == nil {
		binding, found := a.catalog[id]
		metadata, known := a.usageMetadata[id]
		if !found || !known {
			return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeBindingMissing, "selected_binding_missing")
		}
		return binding, metadata, nil
	}
	view := a.runtime.Diagnostics()
	runtimeRevision = view.ActiveRevision
	if err := ctx.Err(); err != nil {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, err
	}
	if view.Closed {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeRouteUnavailable, "runtime_closed")
	}
	if view.Held {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeRouteUnavailable, "runtime_publication_held")
	}
	for _, selected := range view.Bindings {
		if selected.Binding.ModelBindingID == id {
			return selected.Binding, selected.Metadata, nil
		}
	}
	// A runtime-backed host never falls back to its startup maps.
	if named := a.explainBinding(ctx, "ERR-RUNTIME-BINDING-MISSING", id); named != nil {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, *named
	}
	return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeBindingMissing, "selected_binding_missing")
}

func usageBindingUnavailable(code seam.Code, cause string) seam.TypedError {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "The selected model is not available right now, so its usage can't be shown.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.usage", Type: cause}}
}
