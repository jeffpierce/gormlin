package bridge

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type startupRecoveryStopFunc func(context.Context, seam.RecoveryStopRequest) (seam.RecoveryStopReply, error)

func (f startupRecoveryStopFunc) StopRecovery(ctx context.Context, req seam.RecoveryStopRequest) (seam.RecoveryStopReply, error) {
	return f(ctx, req)
}

func TestRecoveryStopBypassesStartupQueue(t *testing.T) {
	ctx := context.Background()
	lanes := NewLanes(nil)
	defer lanes.Close(ctx)
	normal := startupNormalDeps(lanes, &fakeAuthority{})
	var installed atomic.Bool
	called := make(chan seam.RecoveryStopRequest, 2)
	owner := func() seam.RecoveryStopAuthority {
		if !installed.Load() {
			return nil
		}
		return startupRecoveryStopFunc(func(_ context.Context, req seam.RecoveryStopRequest) (seam.RecoveryStopReply, error) {
			called <- req
			return seam.RecoveryStopReply{CommandID: req.CommandID, Outcome: "already_stopping"}, nil
		})
	}
	desktop, phone := &startupPage{}, &viewerPromotionPage{}
	gate := AttachStartup(desktop, StartupDeps{StartupRecoveryStop: owner, Endpoint: normal.Endpoint, Lanes: lanes})
	defer gate.Close()
	ready := hostwire.HostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "startup-stop", ChatOnly: true, Endpoint: normal.Endpoint}
	viewer, err := NewStartupViewerSession(phone, Deps{StartupRecoveryStop: owner, Endpoint: normal.Endpoint,
		Lanes: lanes, Conversations: normal.Conversations, Journal: &startupJournalStub{}}, ready)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Retire(ctx)
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}
	pages := []*startupPage{desktop, &phone.startupPage}
	press := func(page *startupPage, corr string) replyView {
		t.Helper()
		req := seam.RecoveryStopRequest{ConversationID: "conversation", AttemptOperationID: "retained-attempt", CommandID: seam.OpaqueID(corr)}
		page.invoke("command", rawEnvelope(t, SchemaRecoveryStop, corr, req))
		return waitReply(t, page, corr)
	}
	for i, page := range pages {
		got := press(page, []string{"desktop-no-owner", "lan-no-owner"}[i])
		if got.Schema != SchemaBridgeError || got.Payload["code"] != string(seam.CodeRouteUnavailable) {
			t.Fatalf("no attempt owner: %#v", got)
		}
	}
	installed.Store(true)
	for i, page := range pages {
		corr := []string{"desktop-stop", "lan-stop"}[i]
		got := press(page, corr)
		if got.Schema != SchemaRecoveryStop || got.Payload["outcome"] != "already_stopping" {
			t.Fatalf("ready attempt owner: %#v", got)
		}
		req := <-called
		if req.CommandID != seam.OpaqueID(corr) || req.ConversationID != "conversation" || req.AttemptOperationID != "retained-attempt" {
			t.Fatalf("wrong target: %#v", req)
		}
	}
	if gate.Depth() != 0 {
		t.Fatal("recovery Stop waited for normal publication")
	}
}
