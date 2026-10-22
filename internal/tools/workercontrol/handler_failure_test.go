package workercontrol

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadOnlyFailurePreservesTypedCauseWithoutMutationUncertainty(t *testing.T) {
	typed := &seam.TypedError{Code: "ERR-EXACT-TARGET", Message: "Use the accepted invocation operation ID.",
		UnderlyingCause: seam.UnderlyingCause{Source: "worker_query", Type: "child_origin", Message: "PRIVATE_RAW_PROVIDER_BODY"}}
	for _, action := range []string{"query", "read", "history"} {
		out := serviceFailure(action, fmt.Errorf("transport wrapper: %w", typed))
		if out.Code != typed.Code || out.Message != typed.Message || out.Source != "worker_query" || out.Cause != "child_origin" || !out.ReadOnly || out.PossibleControlEffect {
			t.Fatalf("read-only wire cause lost: %+v", out)
		}
		raw, err := json.Marshal(out)
		if err != nil || strings.Contains(string(raw), "PRIVATE_RAW_PROVIDER_BODY") || strings.Contains(string(raw), "transport wrapper") {
			t.Fatalf("failure exposed raw underlying text: %s %v", raw, err)
		}
	}
	mutation := serviceFailure("steer", errors.New("PRIVATE_RAW_PROVIDER_BODY"))
	if mutation.ReadOnly || !mutation.PossibleControlEffect || strings.Contains(mutation.Message, "PRIVATE_RAW_PROVIDER_BODY") {
		t.Fatalf("mutation uncertainty or redaction lost: %+v", mutation)
	}
}
