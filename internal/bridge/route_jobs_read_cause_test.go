package bridge

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A refused Jobs read logs the typed cause, not only the public message.
func TestJobsReadFailureLogsCause(t *testing.T) {
	var buf bytes.Buffer
	err := seam.TypedError{Code: seam.CodeAgentUnavailable, Message: "The standing-agent definition is unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: "projection_owner_or_bound"}}
	now := time.Now()
	logJobsRead(slog.New(slog.NewJSONHandler(&buf, nil)), Envelope{}, now, now, 0, 0, "read_failed", err)
	if !strings.Contains(buf.String(), `"cause_type":"projection_owner_or_bound"`) {
		t.Fatalf("cause missing: %s", buf.String())
	}
}
