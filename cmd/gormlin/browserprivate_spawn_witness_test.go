//go:build ceftrustedinput && windows

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func TestPrivateBrowserSpawnedTabAccessWitness(t *testing.T) {
	if runPrivateWitnessChild(t) {
		return
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><title>Private local fixture</title><p>Private local fixture</p>")
	}))
	t.Cleanup(server.Close)
	w := startPrivateBrowserWitness(t, slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, b, host := w.ctx, w.browser, w.host
	if allow, _ := b.privateAgentsDefault(); !allow {
		t.Fatal("the Admin default must be On")
	}
	child, err := b.openExtensionWindow(ctx, host, "", true)
	if err != nil {
		t.Fatal(err)
	}
	openerID := child.TabID
	control := func(cmd seam.BrowserControlEvent) {
		t.Helper()
		result, err := b.BrowserControl(ctx, cmd)
		if err != nil || result.Outcome != seam.BrowserOutcomeAccepted {
			t.Fatalf("%s: outcome=%s error=%s err=%v", cmd.Action, result.Outcome, result.Error, err)
		}
	}
	off := false
	control(seam.BrowserControlEvent{Action: seam.BrowserActionSetPrivateAgentAccess, TabID: openerID, AgentReadable: &off})
	b.mu.Lock()
	openerTab := b.tabByIDLocked(openerID)
	b.mu.Unlock()
	if openerTab == nil {
		t.Fatalf("Private opener %s was not registered", openerID)
	}
	opener := openerTab.Handle
	if err := host.NavigateContext(ctx, opener, server.URL+"/opener"); err != nil {
		t.Fatal(err)
	}
	waitPrivatePopupValue(t, ctx, host, opener, "document.title", "Private local fixture")
	waitPrivatePopupWitness(t, ctx, "opener address projected into keyboard source owner", func(context.Context) (bool, any) {
		b.mu.Lock()
		defer b.mu.Unlock()
		tab := b.tabs[opener]
		if tab == nil {
			return false, "no opener tab"
		}
		return tab.URL == server.URL+"/opener", tab.URL
	})
	family := &browsertools.Family{Host: b.adapter, DOM: cefDOM{hostAdapter: b.adapter, wiring: b},
		BeginAction: b.beginBrowserAgentAction, GuardTarget: b.guardAgentTarget, ListTabs: b.listToolTabs}
	for _, step := range []struct {
		name string
		open func() error
	}{
		{"link menu route", func() error {
			b.routeEvent(cef.Event{Kind: cef.EventOpenLinkTab, Handle: opener, LinkURL: server.URL + "/link"})
			return nil
		}},
		{"view source shortcut", func() error {
			return b.viewTabSource(ctx, opener)
		}},
	} {
		t.Run(step.name, func(t *testing.T) {
			if err := step.open(); err != nil {
				t.Fatal(err)
			}
			var spawnedID string
			waitPrivatePopupWitness(t, ctx, "spawned Private tab selected", func(context.Context) (bool, any) {
				b.mu.Lock()
				defer b.mu.Unlock()
				tab := b.activeTabLocked()
				if tab == nil {
					return false, "no active tab"
				}
				spawnedID = tab.ID
				return tab.ID != openerID && tab.Private, fmt.Sprintf("tab=%s private=%t", tab.ID, tab.Private)
			})
			result, err := family.Dispatch(ctx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Arguments: []byte(`{"action":"read_page"}`)})
			assertPrivateWitnessRefusal(t, result, err, "agent access is off")
			control(seam.BrowserControlEvent{Action: seam.BrowserActionSwitchTab, TabID: openerID})
			control(seam.BrowserControlEvent{Action: seam.BrowserActionCloseTab, TabID: spawnedID})
		})
	}
}
