package bridge

import (
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouter_WindowControl_Success(t *testing.T) {
	ch := &fakePageChannel{}
	deps := Deps{
		Authority: &fakeAuthority{},
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
		WindowControl: func(action string) (string, error) {
			if action != string(WindowActionMaximize) {
				t.Fatalf("handler got action %q, want %q", action, WindowActionMaximize)
			}
			return "maximized", nil
		},
	}
	Attach(ch, deps)

	ch.invoke("command", rawEnvelope(t, SchemaWindowControl, "corr-win", map[string]any{
		"action": WindowActionMaximize,
	}))
	waitForPosts(t, ch, 1)

	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	out, ok := posts[0].payload.(outboundPayload)
	if !ok {
		t.Fatalf("want outboundPayload, got %T", posts[0].payload)
	}
	if out.SchemaVersion != SchemaWindowControl {
		t.Fatalf("want schema %q, got %q", SchemaWindowControl, out.SchemaVersion)
	}
	body, ok := out.Inner.(WindowControlReply)
	if !ok {
		t.Fatalf("want WindowControlReply inner, got %T", out.Inner)
	}
	if body.ObservedState != "maximized" || body.Action != WindowActionMaximize {
		t.Fatalf("want maximize observed maximized, got %#v", body)
	}
}

func TestRouter_WindowControl_ReadStateReturnsObservationWithoutAction(t *testing.T) {
	ch := &fakePageChannel{}
	deps := Deps{
		Authority: &fakeAuthority{},
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
		WindowControl: func(action string) (string, error) {
			if action != string(WindowActionReadState) {
				t.Fatalf("handler got action %q, want read-state", action)
			}
			return "maximized", nil
		},
	}
	Attach(ch, deps)

	ch.invoke("command", rawEnvelope(t, SchemaWindowControl, "corr-win-read", map[string]any{
		"action": WindowActionReadState,
	}))
	waitForPosts(t, ch, 1)
	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	out, ok := posts[0].payload.(outboundPayload)
	if !ok {
		t.Fatalf("want outboundPayload, got %T", posts[0].payload)
	}
	body, ok := out.Inner.(WindowControlReply)
	if !ok || body.ObservedState != "maximized" {
		t.Fatalf("want maximized observation, got %#v", out.Inner)
	}
}

func TestRouter_WindowControl_UnknownAction(t *testing.T) {
	ch := &fakePageChannel{}
	deps := Deps{
		Authority: &fakeAuthority{},
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
		WindowControl: func(action string) (string, error) {
			t.Fatal("handler must not be called for an unknown action")
			return "", nil
		},
	}
	Attach(ch, deps)

	ch.invoke("command", rawEnvelope(t, SchemaWindowControl, "corr-win-bad", map[string]any{
		"action": "levitate",
	}))

	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	errPayload, ok := posts[0].payload.(errorPayload)
	if !ok {
		t.Fatalf("want errorPayload, got %T", posts[0].payload)
	}
	if errPayload.Error.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("want code %q, got %q", seam.CodeProtocolUnqualified, errPayload.Error.Code)
	}
}

func TestRouter_WindowControl_HandlerError(t *testing.T) {
	ch := &fakePageChannel{}
	wantErr := fmt.Errorf("shell: window state operation %q failed: Windows reported %q after %s", "close", "normal", "close")
	deps := Deps{
		Authority: &fakeAuthority{},
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
		WindowControl: func(action string) (string, error) {
			return "normal", wantErr
		},
	}
	Attach(ch, deps)

	ch.invoke("command", rawEnvelope(t, SchemaWindowControl, "corr-win-err", map[string]any{
		"action": WindowActionClose,
	}))
	waitForPosts(t, ch, 1)

	posts := ch.snapshot()
	errPayload, ok := posts[0].payload.(errorPayload)
	if !ok {
		t.Fatalf("want errorPayload, got %T", posts[0].payload)
	}
	if errPayload.Error.Code != seam.CodeRouteUnavailable {
		t.Fatalf("want code %q, got %q", seam.CodeRouteUnavailable, errPayload.Error.Code)
	}
	if errPayload.Payload.Message != wantErr.Error() {
		t.Fatalf("want message %q, got %q", wantErr.Error(), errPayload.Payload.Message)
	}
}

func TestRouter_WindowControl_NotWired(t *testing.T) {
	ch := &fakePageChannel{}
	deps := Deps{
		Authority: &fakeAuthority{},
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
		// WindowControl deliberately left nil.
	}
	Attach(ch, deps)

	ch.invoke("command", rawEnvelope(t, SchemaWindowControl, "corr-win-unwired", map[string]any{
		"action": WindowActionMinimize,
	}))

	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	errPayload, ok := posts[0].payload.(errorPayload)
	if !ok {
		t.Fatalf("want errorPayload, got %T", posts[0].payload)
	}
	if errPayload.Error.Code != seam.CodeRouteUnavailable {
		t.Fatalf("want code %q, got %q", seam.CodeRouteUnavailable, errPayload.Error.Code)
	}
}
