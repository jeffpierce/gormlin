package review

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRunSetParentSelectionCause(t *testing.T) {
	source := runSetSource(seam.RunReviewRepositorySource{LocationID: "repo", Repository: "repo", Files: []seam.RunReviewFileSource{runSetFileSource("file")}})
	endpoint := seam.SurfaceEndpoint{PrincipalID: source.PrincipalID}
	source.Binding = seam.WorkBindingIntent{}
	err := validateRunSetSource(source, endpoint, source.Reference)
	var cause seam.TypedError
	if !errors.As(err, &cause) || cause.UnderlyingCause.Source != "internal/review" || cause.UnderlyingCause.Type != "run_set_parent_selection" {
		t.Fatalf("missing parent selection lost its specific cause: %v", err)
	}
	source.RouteModel = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", VendorModelID: "claude-sonnet-5-5"}}
	if err = validateRunSetSource(source, endpoint, source.Reference); err != nil {
		t.Fatalf("retained route-model parent refused: %v", err)
	}
	source.Binding.ModelBindingID = "binding"
	if err = validateRunSetSource(source, endpoint, source.Reference); !errors.As(err, &cause) || cause.UnderlyingCause.Type != "run_set_parent_selection" {
		t.Fatalf("ambiguous binding plus route selection accepted: %v", err)
	}
}
