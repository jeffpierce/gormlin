package contextwindow

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type windowEvidence struct {
	window    *seam.UsageModelWindow
	attemptID seam.OpaqueID
	observed  *time.Time
}

// resolveModelWindow keeps numerator and denominator evidence independent. A
// missing window on the final round cannot discard one retained by this exact
// operation, and refreshing a picker receipt cannot invalidate a captured limit.
func resolveModelWindow(ctx context.Context, reader seam.UsageContextReader, inventory Inventory,
	view *seam.UsageAttemptView, choice seam.RouteModelIntent) (*windowEvidence, string) {
	if evidence := retainedWindow(view.Attribution); evidence != nil {
		return evidence, ""
	}
	if windows, ok := reader.(seam.UsageModelWindowReader); ok && view.Attribution.OperationID != "" {
		previous, err := windows.RetainedOperationModelWindow(ctx, view.Attribution)
		if err != nil {
			return nil, "request_window_read_failed"
		}
		// Earlier in this operation by dispatch ordinal, not by the clock.
		if previous != nil && previous.Attribution.OperationID == view.Attribution.OperationID &&
			previous.Attribution.ConversationID == view.Attribution.ConversationID &&
			previous.Attribution.AttemptID != view.Attribution.AttemptID &&
			earlierRequest(previous.Attribution, view.Attribution) &&
			previous.Attribution.SelectedRouteModel != nil &&
			seam.SameRouteModelSelection(previous.Attribution.SelectedRouteModel.RouteModelIntent, choice) {
			if evidence := retainedWindow(previous.Attribution); evidence != nil {
				return evidence, ""
			}
		}
	}
	window, reason := selectedModelWindow(ctx, inventory, choice)
	if reason != "" {
		return nil, reason
	}
	return &windowEvidence{window: window, observed: window.ObservedAt}, ""
}

func earlierRequest(previous, latest seam.UsageAttribution) bool {
	before, _ := seam.ContextAttemptBefore(previous, latest)
	return before
}

// RecordedGuideWindow estimates the guide window from this request alone,
// before any inventory refresh. A runner can shorten the guide further than
// the admission budget, but cannot enlarge it. Zero means neither was recorded.
func RecordedGuideWindow(view *seam.UsageAttemptView) (int64, string) {
	a := view.Attribution
	route := a.SelectedRouteModel
	if route == nil {
		return 0, ""
	}
	var tokens int64
	var source string
	consider := func(n int64, basis string) {
		w := budgetWindow(route.RouteTypeID, route.VendorModelID, n, basis, "", a)
		if effective := contextbudget.LimitWindow(w.Tokens, a.ContextWindowTokens); tokens == 0 || effective <= tokens {
			tokens, source = effective, w.Source
		}
	}
	if retained := retainedWindow(a); retained != nil {
		consider(retained.window.InputTokenLimit, seam.ContextWindowSourceRouteInventory)
	}
	if reported := requestWindowFacts(view.LastObservation); reported.window > 0 {
		consider(reported.window, reported.source)
	}
	return tokens, source
}

func retainedWindow(a seam.UsageAttribution) *windowEvidence {
	w, choice := a.ModelWindow, a.SelectedRouteModel
	if w == nil || choice == nil || a.AttemptID == "" || w.ObservationID == "" ||
		w.InputTokenLimit <= 0 || w.VendorModelID != choice.VendorModelID || choice.ExplicitUnverified {
		return nil
	}
	observed := w.ObservedAt
	if observed != nil && observed.IsZero() {
		return nil
	}
	if observed == nil {
		// Older rows have no window timestamp. Only the exact recorded inventory
		// coordinate can supply that time; another receipt's time is not evidence.
		if w.ObservationID != choice.ObservationID {
			return nil
		}
		if !choice.ObservationAt.IsZero() {
			stamp := choice.ObservationAt
			observed = &stamp
		}
	}
	return &windowEvidence{window: w, attemptID: a.AttemptID, observed: observed}
}
