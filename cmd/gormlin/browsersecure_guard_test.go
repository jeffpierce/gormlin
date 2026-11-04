package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// secureProbe builds a wiring with one normal and one secure tab, the secure one active.
func secureProbe(t *testing.T) (*browserWiring, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	normal := &browserTabState{ID: "normal", Handle: cef.Handle(1), URL: "https://open.test/a", Title: "Open"}
	secure := &browserTabState{ID: "sec", Handle: cef.Handle(2), URL: "https://Portal.Secure.test:8443/p?q=ZZPSEUDO7731-q#f", Title: "ZZPSEUDO7731-title", Secure: true}
	b := &browserWiring{
		log:      slog.New(slog.NewTextHandler(&logs, nil)),
		tabs:     map[cef.Handle]*browserTabState{normal.Handle: normal, secure.Handle: secure},
		tabOrder: []cef.Handle{normal.Handle, secure.Handle}, activeHandle: secure.Handle, activeTabID: secure.ID,
		attached: true,
	}
	return b, &logs
}

func TestSecureTabRefusesAgentActions(t *testing.T) {
	b, logs := secureProbe(t)
	family := &browsertools.Family{GuardTarget: b.guardAgentTarget}
	for _, args := range []string{`{"action":"read_page"}`, `{"action":"evaluate","script":"1"}`, `{"action":"screenshot"}`,
		`{"action":"navigate","url":"https://x.test/"}`, `{"action":"switch_tab","tab_id":"sec"}`, `{"action":"close_tab","tab_id":"sec"}`} {
		_, err := family.Dispatch(context.Background(), tools.ToolCall{ID: "c1", Arguments: []byte(args)})
		var be *browsertools.Error
		if !errors.As(err, &be) || be.Code != browsertools.CodeSecureTabAgentRefused || be.Message != browsertools.SecureTabAgentRefusal {
			t.Fatalf("%s: err=%v, want secure_tab_agent_refused", args, err)
		}
	}
	out := logs.String()
	if !strings.Contains(out, "browser.secure.refused") || !strings.Contains(out, "origin=https://portal.secure.test:8443") {
		t.Fatalf("receipt missing or not origin-only:\n%s", out)
	}
	for _, leak := range []string{"ZZPSEUDO7731", "/p?q", "Portal.Secure"} {
		if strings.Contains(out, leak) {
			t.Fatalf("receipt leaks %q:\n%s", leak, out)
		}
	}
}

func TestSecureTabOmittedFromAgentListing(t *testing.T) {
	b, _ := secureProbe(t)
	list := b.listToolTabs()
	if len(list.Tabs) != 1 || list.Tabs[0].ID != "normal" || list.ActiveTabID != "" {
		t.Fatalf("listing exposes the secure tab: %+v", list)
	}
}

func TestSecureTabSecondLineAndStores(t *testing.T) {
	b, _ := secureProbe(t)
	if err := b.guardHandleRead(context.Background(), "browser.read", cef.Handle(2)); err == nil {
		t.Fatal("native read on a secure handle was allowed")
	}
	if err := b.guardHandleRead(context.Background(), "browser.read", cef.Handle(1)); err != nil {
		t.Fatalf("normal handle refused: %v", err)
	}
	if !b.refuseSecureStore(context.Background(), "bookmark", b.tabs[cef.Handle(2)]) || b.refuseSecureStore(context.Background(), "bookmark", b.tabs[cef.Handle(1)]) {
		t.Fatal("store refusal does not follow the tab's Secure flag")
	}
	tabs := []seam.BrowserTab{{ID: "normal"}, {ID: "sec", Secure: true}}
	kept, active := persistableTabs(tabs, "sec")
	if len(kept) != 1 || kept[0].ID != "normal" || active != "" {
		t.Fatalf("persisted layout carries a secure tab: %+v active=%q", kept, active)
	}
	if _, ok := (browserWebMCPTabs{b: b}).Active(); ok {
		t.Fatal("webmcp sees the secure active tab")
	}
}
