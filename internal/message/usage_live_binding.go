package message

import (
	"context"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Selection describes the current activated binding, not a historical attempt.
// Diagnostics copies the binding and metadata together without acquiring a
// credential or lease. Bracket that copy with durable revision observations so
// a publication cannot mix current metadata with a different configuration.
func (a *Authority) selectedUsageBinding(ctx context.Context, id seam.OpaqueID) (binding seam.BindingCoordinate, metadata seam.UsageBindingMetadata, failure error) {
	var observedRevision, runtimeRevision uint64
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
			"config_revision", observedRevision, "runtime_revision", runtimeRevision, "cause_type", cause)
	}()
	if a.runtime == nil {
		binding, found := a.catalog[id]
		metadata, known := a.usageMetadata[id]
		if !found || !known {
			return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeBindingMissing, "selected_binding_missing")
		}
		return binding, metadata, nil
	}
	before, err := a.acceptanceRevision(ctx)
	if err != nil {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeRouteUnavailable, "configuration_read_failed")
	}
	revision, err := strconv.ParseUint(before.String(), 10, 63)
	observedRevision = revision
	if err != nil || revision == 0 || strconv.FormatUint(revision, 10) != before.String() {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeConfigStale, "configuration_revision_invalid")
	}
	view := a.runtime.Diagnostics()
	runtimeRevision = view.ActiveRevision
	after, err := a.acceptanceRevision(ctx)
	if err != nil {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeRouteUnavailable, "configuration_read_failed")
	}
	if err := ctx.Err(); err != nil {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, err
	}
	if after.String() != before.String() || view.ActiveRevision != revision {
		return seam.BindingCoordinate{}, seam.UsageBindingMetadata{}, usageBindingUnavailable(seam.CodeConfigStale, "runtime_revision_mismatch")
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
		Message:         "The selected usage binding is unavailable at the current provider configuration. Refresh provider settings and usage.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.usage", Type: cause}}
}
