package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// rejectingEndpoint is a managed process whose turn/start gets a JSON-RPC
// error back, exactly as the captured-auth session returns it.
type rejectingEndpoint struct {
	code     int64
	done     chan struct{}
	closeErr error
	turns    int
}

func (e *rejectingEndpoint) Do(_ context.Context, method string, _ any, out any) error {
	if method == methodTurnStart {
		e.turns++
		return &appserver.CapturedAuthError{Cause: "request_rejected", Code: e.code, CauseChain: []string{"rejection:unclassified"}}
	}
	return json.Unmarshal([]byte(`{"thread":{"id":"thread-1","status":{"type":"idle"},"turns":[]}}`), out)
}
func (e *rejectingEndpoint) Notifications() <-chan managedprocess.Event { return nil }
func (e *rejectingEndpoint) Done() <-chan struct{}                      { return e.done }
func (e *rejectingEndpoint) Failure() error                             { return nil }
func (e *rejectingEndpoint) PID() int                                   { return 4242 }
func (e *rejectingEndpoint) Affinity() seam.NativeHomeAffinity          { return seam.NativeHomeAffinity{} }
func (e *rejectingEndpoint) Close() error {
	select {
	case <-e.done:
	default:
		close(e.done)
	}
	return e.closeErr
}

// capturedTestCredential is the managed route's protocol credential shape.
type capturedTestCredential struct{ localRefusalCredential }

func (capturedTestCredential) SourceIdentity() string                                     { return "source-1" }
func (capturedTestCredential) ApplyCodexAuth(context.Context, seam.CodexAuthTarget) error { return nil }

// A non-definitive turn/start rejection on the managed path must reach the
// user as Codex's named refusal, never the generic "check Admin" sentence,
// and must keep started=true (the turn may have run).
func TestManagedTurnStartRejectionIsNamed(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	transport := newManagedTransport(&rejectingEndpoint{code: -32603, done: make(chan struct{})}, log)
	control := &seam.ContinuationControl{
		Decision:    seam.ContinuationDecision{Mode: seam.ContinuationEmpty},
		BeforeTurn:  func(context.Context, seam.ContinuationDecision, seam.ProviderSession) error { return nil },
		ObserveTurn: func(context.Context, seam.ProviderSession) error { return nil },
	}
	req := seam.DispatchRequest{PermissionTier: testFullTier, Command: seam.SendCommand{Input: seam.TextContent("hello")}, Continuation: control,
		Credential: capturedTestCredential{}, Binding: seam.BindingCoordinate{VendorModelID: "model-1"}}
	adapter := New("binding-1", transport, log)
	out, err := adapter.dispatch(context.Background(), req, nil, transport, true)
	if err == nil || out.Failure == nil {
		t.Fatalf("rejection was not returned as a failure: out=%#v err=%v", out, err)
	}
	t.Logf("user sees: %s", out.Failure.Message)
	if out.Failure.UnderlyingCause.Type != "turn_start_rejected" || out.Failure.UnderlyingCause.ProviderStatus != "rpc:-32603" ||
		!strings.Contains(out.Failure.Message, "Codex refused to start this turn") ||
		!strings.Contains(out.Failure.Message, "check the conversation before sending again") {
		t.Fatalf("failure is not the named refusal: %#v", out.Failure)
	}
	if out.Started == nil || !*out.Started {
		t.Fatalf("a non-definitive rejection must keep started=true, got %v", out.Started)
	}
	if !strings.Contains(logs.String(), "managed Codex turn/start rejected") {
		t.Fatalf("decision log missing:\n%s", logs.String())
	}
}

// Exercise the managed turn dispatcher and its transport bridge, including
// actual cleanup. Cleanup has its own diagnostic and must not take the
// return slot away from an earlier callback or provider failure.
func TestManagedCleanupDoesNotReplacePrimaryDispatchError(t *testing.T) {
	callbackErr := errors.New("synthetic callback failure")
	cleanupErr := errors.New("synthetic private cleanup detail")
	for _, tc := range []struct {
		name          string
		beforeTurnErr error
	}{
		{"before_send", callbackErr},
		{"turn_start_rejected", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			endpoint := &rejectingEndpoint{code: -32603, done: make(chan struct{}), closeErr: cleanupErr}
			transport := newManagedTransport(endpoint, log)
			control := &seam.ContinuationControl{
				Decision: seam.ContinuationDecision{Mode: seam.ContinuationEmpty},
				BeforeTurn: func(context.Context, seam.ContinuationDecision, seam.ProviderSession) error {
					return tc.beforeTurnErr
				},
				ObserveTurn: func(context.Context, seam.ProviderSession) error { return nil },
			}
			req := seam.DispatchRequest{PermissionTier: testFullTier, Command: seam.SendCommand{Input: seam.TextContent("hello")},
				Continuation: control, Credential: capturedTestCredential{}, Binding: seam.BindingCoordinate{VendorModelID: "model-1"}}
			adapter := New("binding-1", transport, log)
			out, err := adapter.dispatch(context.Background(), req, nil, transport, true)
			if !strings.Contains(logs.String(), "managed_cleanup_or_output_unconfirmed") ||
				strings.Contains(logs.String(), cleanupErr.Error()) {
				t.Fatalf("want a bounded cleanup diagnostic: %s", logs.String())
			}
			if out.Started == nil {
				t.Fatal("missing start evidence")
			}
			if tc.beforeTurnErr != nil {
				if !errors.Is(err, callbackErr) || out.Failure != nil || *out.Started || endpoint.turns != 0 {
					t.Fatalf("cleanup replaced callback failure or changed send evidence: err=%v failure=%#v started=%v starts=%d",
						err, out.Failure, *out.Started, endpoint.turns)
				}
				return
			}
			var typed seam.TypedError
			if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "turn_start_rejected" ||
				out.Failure == nil || out.Failure.UnderlyingCause.Type != "turn_start_rejected" || !*out.Started || endpoint.turns != 1 {
				t.Fatalf("cleanup replaced provider rejection or changed send evidence: err=%v failure=%#v started=%v starts=%d",
					err, out.Failure, *out.Started, endpoint.turns)
			}
		})
	}
}
