package bridge

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func guiBindingIntent() seam.BindingIntent {
	return seam.BindingIntent{ModelBindingID: "binding-1", AccountID: "account-1",
		RouteInstanceID: "route-1", RouteTypeID: "route-type-1", VendorModelID: "model-1",
		ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "payer-1"}
}

func guiDeps(auth *fakeAuthority) Deps {
	return Deps{Authority: auth, Store: &fakeStore{}, Conversations: guiSendCatalog{}, Endpoint: &seam.SurfaceEndpoint{
		EndpointID: "endpoint-1", PrincipalID: "principal-1", HostID: "host-1",
	}, Lanes: NewLanes(nil)}
}

type guiSendCatalog struct{ seam.ConversationCatalogStore }

func (guiSendCatalog) CurrentSendAttachment(_ context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (seam.AttachmentCoordinate, error) {
	return seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: id, AttachmentID: "host-attachment", AttachmentRevision: 3}, nil
}

func TestRouterSendGUIRequiresExpectedBinding(t *testing.T) {
	ch := &fakePageChannel{}
	called := false
	auth := &fakeAuthority{sendFunc: func(context.Context, seam.SendCommand, message.Sink) (seam.Accepted, error) {
		called = true
		return seam.Accepted{}, nil
	}}
	Attach(ch, guiDeps(auth))

	ch.invoke("command", rawEnvelope(t, SchemaMessageSend, "corr-missing-binding", map[string]any{
		"command_id": "cmd-1", "model_binding_id": "binding-1", "execution_mode": "ordinary",
	}))
	posts := ch.snapshot()
	if called || len(posts) != 1 {
		t.Fatalf("missing expected binding called authority=%t posts=%d, want false/one refusal", called, len(posts))
	}
	errPayload, ok := posts[0].payload.(errorPayload)
	if !ok || errPayload.Error.Code != seam.CodeConfigInvalid {
		t.Fatalf("missing expected binding reply = %#v, want ERR-CONFIG-INVALID", posts[0].payload)
	}
}

func TestRouterSendGUIPreservesExpectedBinding(t *testing.T) {
	ch := &fakePageChannel{}
	want := guiBindingIntent()
	var got seam.SendCommand
	done := make(chan struct{})
	auth := &fakeAuthority{sendFunc: func(_ context.Context, cmd seam.SendCommand, sink message.Sink) (seam.Accepted, error) {
		got = cmd
		if err := sink.Accepted(seam.Accepted{CommandID: cmd.CommandID}); err != nil {
			t.Errorf("sink.Accepted: %v", err)
		}
		close(done)
		return seam.Accepted{CommandID: cmd.CommandID}, nil
	}}
	Attach(ch, guiDeps(auth))
	ch.invoke("command", rawEnvelope(t, SchemaMessageSend, "corr-binding", map[string]any{
		"command_id": "cmd-2", "conversation_id": "conversation-1", "model_binding_id": "binding-1",
		"execution_mode": "ordinary", "expected_binding": want,
		"attachment_id": "stale-page-attachment", "attachment_revision": 1,
		"origin": map[string]any{"kind": "work"}, "endpoint": map[string]any{"endpoint_id": "other"},
	}))
	waitFor(t, done)
	if got.ExpectedBinding == nil || *got.ExpectedBinding != want {
		t.Fatalf("authority received expected binding = %#v, want %#v", got.ExpectedBinding, want)
	}
	if got.Origin == nil || got.Origin.Kind != "local-gui" || got.Origin.AttachmentID != "host-attachment" ||
		got.Origin.AttachmentRevision != 3 || got.Origin.Endpoint.EndpointID != "endpoint-1" || got.Origin.ConversationID != "conversation-1" {
		t.Fatalf("authority origin = %#v, want local-gui", got.Origin)
	}
}
