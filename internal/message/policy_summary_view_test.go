package message

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A held turn saved by a build with the retained-source envelope fails by name
// instead of retrying; the plain views it could also have saved still prepare.
func TestRetiredSummaryViewFailsHeldTurnByName(t *testing.T) {
	for _, view := range []string{"exact-spans-v1", "opaque-literals-v1"} {
		_, _, err := requalifyPolicySummarySource(policySummaryCursor{SourceView: view}, policyCheckpointState{},
			seam.DispatchRequest{}, seam.DispatchRequest{}, nil, 0, nil)
		var typed seam.TypedError
		if !isRetiredSummaryView(err) || !errors.As(err, &typed) || typed.Code != seam.CodeContextSummaryFailed ||
			!strings.Contains(typed.Message, view) || typed.UnderlyingCause.Reason != retiredSummaryViewReason {
			t.Fatalf("view %s: err = %v", view, err)
		}
	}
	for _, view := range []string{contextplan.SourceViewHistorical, contextplan.SourceViewCanonical} {
		if !contextplan.ValidSourceView(view) {
			t.Fatalf("plain view %s is not valid", view)
		}
	}
}
