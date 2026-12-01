package gemini

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// imggate review a3: the Gemini "history carried earlier generated images"
// line names operation_id, trace_id and account_id once each, as written by
// the real dispatch observation path (newObs + planned).
func TestGeneratedImageReplayLineNamesEachIDOnce(t *testing.T) {
	var buf bytes.Buffer
	binding := seam.BindingCoordinate{ModelBindingID: "mb", AccountID: "acct-gemini", RouteInstanceID: "route-gemini",
		RouteTypeID: RouteType, VendorModelID: "gemini-3-pro", ExecutionMode: seam.ExecutionModeOrdinary}
	a := &Adapter{binding: binding, log: slog.New(slog.NewTextHandler(&buf, nil)).With("module", string(seam.ModuleProviderGemini))}
	req := seam.DispatchRequest{Binding: binding}
	req.Command.OperationID, req.Command.TraceID = "op-1", "trace-1"
	plan := &requestPlan{}
	plan.generated.Sent(seam.ContentBlock{Type: seam.ContentBlockImage, Generated: &seam.GeneratedMedia{Model: "gpt-6.2-sol"}}, "")
	a.newObs(context.Background(), req).planned(context.Background(), req, plan, false, 10)
	var line string
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "history carried earlier generated images") {
			line = l
		}
	}
	t.Log(line)
	if line == "" {
		t.Fatalf("no replay line:\n%s", buf.String())
	}
	for _, key := range []string{" operation_id=", " trace_id=", " account_id=", " module="} {
		if got := strings.Count(line, key); got != 1 {
			t.Errorf("%q appears %d times, want 1", key, got)
		}
	}
	for _, want := range []string{"operation_id=op-1", "trace_id=trace-1", "account_id=acct-gemini", "replayed_as_input_image=1"} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q", want)
		}
	}
}
