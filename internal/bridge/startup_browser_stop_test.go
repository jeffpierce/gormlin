package bridge

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBrowserStopUsesInstalledOwnerBeforeReady(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	gate := AttachStartup(page, StartupDeps{Lanes: lanes})
	defer gate.Close()
	stop := func(corr string) replyView {
		t.Helper()
		page.invoke("command", rawEnvelope(t, SchemaBrowserControl, corr, BrowserControlEvent{Action: BrowserActionStop}))
		return waitReply(t, page, corr)
	}
	if reply := stop("before-browser"); reply.Schema != SchemaBrowserControl || reply.Payload["outcome"] != string(seam.BrowserOutcomeAccepted) {
		t.Fatalf("stop before browser: %#v", reply)
	}
	gate.InstallCloseSafeBrowser(func(_ context.Context, cmd BrowserControlEvent) (BrowserControlResult, error) {
		return BrowserControlResult{Action: cmd.Action, Outcome: seam.BrowserOutcomeIssued, TargetID: "selected", Generation: 2}, nil
	})
	if reply := stop("selected-page"); reply.Schema != SchemaBrowserControl || reply.Payload["target_id"] != "selected" ||
		reply.Payload["outcome"] != string(seam.BrowserOutcomeIssued) {
		t.Fatalf("browser stop bypassed the installed owner: %#v", reply)
	}
	if gate.Depth() != 0 {
		t.Fatal("browser Stop waited for normal publication")
	}
}
