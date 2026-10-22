package bridge

// The native file chooser is a modal OS dialog, so the only way to observe this
// route without a window is to drive the real Router over the real page channel
// with a stub in place of the dialog. These checks protect the two things a
// surface depends on: a cancel is never reported as a failure, and every refusal
// carries one closed cause_type instead of platform text.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stubPickError is what a host picker returns: an error carrying one closed
// classification, exactly like nativeui.PickError.
type stubPickError struct {
	cause seam.RefusalCause
}

func (e *stubPickError) Error() string                   { return "picker refused" }
func (e *stubPickError) RefusalCause() seam.RefusalCause { return e.cause }

func filePickDeps(t *testing.T, handler NativeFilePickHandler) (Deps, *Lanes) {
	t.Helper()
	lanes := NewLanes(DefaultLaneConfig(), nil)
	return Deps{
		Endpoint:       &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:          lanes,
		NativeFilePick: handler,
	}, lanes
}

func sendFilePick(t *testing.T, deps Deps, commandID, purpose string) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": SchemaNativeFilePick,
		"correlation_id": "corr-pick",
		"payload":        map[string]string{"command_id": commandID, "purpose": purpose},
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(KindCommand), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no reply posted for the file chooser command")
	return postedMessage{}
}

func filePickReply(t *testing.T, post postedMessage) NativeFilePickReply {
	t.Helper()
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("unexpected payload type %T", post.payload)
	}
	if outer.SchemaVersion != SchemaNativeFilePick {
		t.Fatalf("unexpected reply schema %q", outer.SchemaVersion)
	}
	reply, ok := outer.Inner.(NativeFilePickReply)
	if !ok {
		t.Fatalf("unexpected inner type %T", outer.Inner)
	}
	return reply
}

func filePickRefusal(t *testing.T, post postedMessage) bridgeErrorPayload {
	t.Helper()
	outer, ok := post.payload.(errorPayload)
	if !ok {
		t.Fatalf("expected a bridge error, got payload type %T", post.payload)
	}
	if outer.SchemaVersion != SchemaBridgeError {
		t.Fatalf("expected a bridge error, got %q", outer.SchemaVersion)
	}
	return outer.Payload
}

func TestNativeFilePickReportsChosenPath(t *testing.T) {
	deps, lanes := filePickDeps(t, func(context.Context, string) (NativeFilePickSelection, bool, error) {
		return NativeFilePickSelection{Path: `C:\Programs\codex\current.exe`, InstallationPath: `C:\ProgramData\npm\codex.cmd`}, false, nil
	})
	defer lanes.Close(context.Background())
	reply := filePickReply(t, sendFilePick(t, deps, "command-1", NativeFilePickPurposeCodexExecutable))
	if reply.Status != "selected" || reply.Path != `C:\Programs\codex\current.exe` || reply.InstallationPath != `C:\ProgramData\npm\codex.cmd` {
		t.Fatalf("unexpected selection: %+v", reply)
	}
	if reply.Provenance != string(seam.ProvenanceUserPicked) || reply.CauseType != seam.RefusalUnclassified {
		t.Fatalf("a picked path must be user-picked and unclassified: %+v", reply)
	}
}

func TestNativeFilePickReportsCancelAsCancel(t *testing.T) {
	deps, lanes := filePickDeps(t, func(context.Context, string) (NativeFilePickSelection, bool, error) {
		return NativeFilePickSelection{}, true, nil
	})
	defer lanes.Close(context.Background())
	reply := filePickReply(t, sendFilePick(t, deps, "command-2", NativeFilePickPurposeCodexExecutable))
	if reply.Status != "cancelled" || reply.Path != "" || reply.InstallationPath != "" || reply.CauseType != seam.RefusalUnclassified {
		t.Fatalf("a cancel is not a failure: %+v", reply)
	}
}

func TestNativeFilePickCarriesClosedCause(t *testing.T) {
	deps, lanes := filePickDeps(t, func(context.Context, string) (NativeFilePickSelection, bool, error) {
		return NativeFilePickSelection{}, false, &stubPickError{cause: seam.RefusalCapabilityNotWired}
	})
	defer lanes.Close(context.Background())
	reply := filePickReply(t, sendFilePick(t, deps, "command-3", NativeFilePickPurposeCodexExecutable))
	if reply.Status != "failed" || reply.CauseType != seam.RefusalCapabilityNotWired {
		t.Fatalf("unsupported platform must arrive classified: %+v", reply)
	}
	if reply.Path != "" {
		t.Fatalf("a failed pick reported a path: %+v", reply)
	}
}

func TestNativeFilePickCancelledContextIsNotAFailure(t *testing.T) {
	deps, lanes := filePickDeps(t, func(context.Context, string) (NativeFilePickSelection, bool, error) {
		return NativeFilePickSelection{}, false, context.Canceled
	})
	defer lanes.Close(context.Background())
	reply := filePickReply(t, sendFilePick(t, deps, "command-4", NativeFilePickPurposeCodexExecutable))
	if reply.Status != "cancelled" || reply.CauseType != seam.RefusalUnclassified {
		t.Fatalf("a cancelled context is a cancel: %+v", reply)
	}
}

func TestNativeFilePickRefusesUnknownPurposeAndUnwiredHost(t *testing.T) {
	deps, lanes := filePickDeps(t, func(context.Context, string) (NativeFilePickSelection, bool, error) {
		t.Fatal("handler ran for an unknown purpose")
		return NativeFilePickSelection{}, false, nil
	})
	defer lanes.Close(context.Background())
	refusal := filePickRefusal(t, sendFilePick(t, deps, "command-5", "arbitrary-purpose"))
	if refusal.CauseType != seam.RefusalUnknownAction {
		t.Fatalf("unknown purpose must be unknown-action: %+v", refusal)
	}
	bare, bareLanes := filePickDeps(t, nil)
	defer bareLanes.Close(context.Background())
	refusal = filePickRefusal(t, sendFilePick(t, bare, "command-6", NativeFilePickPurposeCodexExecutable))
	if refusal.CauseType != seam.RefusalCapabilityNotWired {
		t.Fatalf("an unwired host must be capability-not-wired: %+v", refusal)
	}
}

func TestNativeFilePickClassifiesUnknownErrors(t *testing.T) {
	if cause := filePickCause(errors.New("opaque")); cause != seam.RefusalInternalError {
		t.Fatalf("an unclassified error must fall back, got %q", cause)
	}
	if cause := filePickCause(nil); cause != seam.RefusalUnclassified {
		t.Fatalf("no error must classify nothing, got %q", cause)
	}
}
