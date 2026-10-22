package ollama

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A daemon that is not running must read as "could not reach Ollama; nothing
// was sent", a definite no-request failure, never a stream that "may have
// reached the provider" (audit gap 11). The message authority shows the
// TypedError the adapter exposes through errors.As (preflightDispatchFailure).
func TestUnreachableLocalDaemonIsDefiniteNoRequestFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	_ = listener.Close() // nothing listens there now: the dial is refused
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: localRoute, RouteGeneration: 1, VendorModelID: "qwen3:1.7b", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := NewAdapter(binding, base, &http.Client{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sink := &ollamaTestSink{}
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding, Credential: localTestCredential{},
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary,
			Input: seam.TextContent("hello")}}, sink)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeRouteUnavailable ||
		!strings.Contains(typed.Message, "could not reach the local Ollama server") || !strings.Contains(typed.Message, "Nothing was sent") {
		t.Fatalf("unreachable daemon presentation = %+v (err %v)", typed, err)
	}
	if out.Started == nil || *out.Started || out.TerminalEventType != "" || len(sink.events) != 0 {
		t.Fatalf("unreachable daemon outcome = %+v events=%d", out, len(sink.events))
	}
	if cause := typed.UnderlyingCause; cause.Type != "transport_unreachable" || cause.Reason != "ollama_unreachable" {
		t.Fatalf("unreachable cause = %+v", cause)
	}
}
