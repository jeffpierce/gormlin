package bridge

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRunCaptureFailureAttrsRetainTypedCauseWithoutPayload(t *testing.T) {
	command := seam.RunReviewCaptureCommand{CommandID: "command", SourceSet: seam.RunReviewSetRef{RunID: "run", SourceSetID: "set"}}
	cause := seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "PRIVATE_PAYLOAD",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "run_set_parent_selection", Message: "PRIVATE_PAYLOAD"}}
	for _, err := range []error{cause, &cause, fmt.Errorf("PRIVATE_PAYLOAD: %w", cause), errors.New("PRIVATE_PAYLOAD")} {
		attrs := runCaptureFailureAttrs(command, err)
		values := map[string]any{}
		for i := 0; i < len(attrs); i += 2 {
			values[attrs[i].(string)] = attrs[i+1]
		}
		if values["error_type"] == "Any" || values["error_type"] == "" || strings.Contains(fmt.Sprint(attrs), "PRIVATE_PAYLOAD") {
			t.Fatalf("failure attrs were generic or exposed arbitrary text: %v", attrs)
		}
		if typedCode(err, "") != "" && (values["cause_type"] != "run_set_parent_selection" || values["cause_source"] != "internal/review" || values["code"] != seam.CodeRouteUnavailable) {
			t.Fatalf("actual typed validation cause was discarded: %v", attrs)
		}
	}
}
