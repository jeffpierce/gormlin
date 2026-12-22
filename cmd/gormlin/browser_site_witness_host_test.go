//go:build cefsitewitness && (linux || windows)

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// siteWitnessDelay is how long the witness's resolver takes: long enough that a
// request which did not wait for its verdict would already have left.
const siteWitnessDelay = 300 * time.Millisecond

// The witness's names resolve in Chromium to this machine (*.localhost). The
// gate's own resolver answers from here, so a held request can be watched.
func siteWitnessResolve(_ context.Context, host string) ([]net.IPAddr, error) {
	time.Sleep(siteWitnessDelay)
	if host == "metadata.localhost" {
		return []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}}, nil
	}
	return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
}

func startSiteBlockWitness(t *testing.T, ctx context.Context, root string) (*browserWiring, *cef.Host, cef.Handle) {
	t.Helper()
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	host, err := cef.Start(ctx, cef.Options{Title: "Site block witness", CachePath: filepath.Join(root, "content"), LogPath: filepath.Join(root, "cef.log"), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Shutdown(stop); err != nil {
			t.Error(err)
		}
	})
	rect := cef.Rect{W: 800, H: 600}
	shellHandle, err := host.CreateShellWindow("about:blank", rect, false)
	if err != nil {
		t.Fatal(err)
	}
	created, err := host.CreateBrowserTicket(ctx, "about:blank", rect).Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	db, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	b := newBrowserWiring(Gate{}, nil, log)
	b.webmcp = &webmcp.Service{}
	b.targetID, b.generation, b.attached = "site-witness", 1, true
	b.stageRect, b.stageVisible, b.stageZoom = rect, true, 1
	b.adapter = &cefBrowserHost{host: host, handle: created.Handle, guard: b.guardHandleRead,
		beginPrivateRead: b.beginPrivateRead, events: make(chan browsertools.HostEvent, 64)}
	b.adapter.activeHandle = func() cef.Handle { b.mu.Lock(); defer b.mu.Unlock(); return b.activeHandle }
	b.activeHandle, b.activeTabID = created.Handle, "witness-tab"
	b.tabOrder = []cef.Handle{created.Handle}
	b.tabs = map[cef.Handle]*browserTabState{created.Handle: {ID: b.activeTabID, Handle: created.Handle, Key: created.Key}}
	b.toolbarOrigin = tools.Origin{Kind: "site-witness-operator"}
	rows := []seam.AgentEgress{{Agent: "site-agent", Mode: seam.EgressAllowlist,
		Allow: []string{"127.0.0.1", "held.localhost", "metadata.localhost"}}}
	b.siteRules.Store(&siteRules{rows: rows})
	b.egress = &egress.Guard{Log: log,
		FullAccess: func(ctx context.Context) bool {
			return tools.ExecutionContextFrom(ctx).PermissionTier.Tier == seam.PermissionTierFull
		},
		Security: func() seam.SecurityConfig { return seam.SecurityConfig{Egress: rows} },
	}
	pal, err := palace.Open(ctx, filepath.Join(root, "palace"), "gormlin", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pal.Close(); err != nil {
			t.Error(err)
		}
	})
	b.configureOwnership(db, pal, seam.SurfaceEndpoint{}, nil)
	b.SetRouter(bridge.Attach(siteWitnessPage{}, bridge.Deps{Log: log}))
	if err := b.startOwnership(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.closeOwnership(); err != nil {
			t.Error(err)
		}
	})
	gate := b.newBrowserSiteGate(host)
	gate.resolve = siteWitnessResolve
	b.startSiteGate(host, gate)
	done := make(chan struct{})
	evCtx, stopEvents := context.WithCancel(ctx)
	go func() {
		defer close(done)
		for {
			select {
			case <-evCtx.Done():
				return
			case ev, ok := <-host.Events():
				if !ok {
					return
				}
				if ev.Handle != shellHandle {
					b.routeEvent(ev)
				}
			}
		}
	}()
	t.Cleanup(func() { stopEvents(); <-done })
	return b, host, created.Handle
}

type siteWitnessPage struct{}

func (siteWitnessPage) PostToPage(seam.ModuleName, string, any) error { return nil }
func (siteWitnessPage) OnPageMessage(func(string, json.RawMessage))   {}
