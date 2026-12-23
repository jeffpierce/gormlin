package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

type localTitleConfig struct{ seam.ConfigControl }

// The native events of a tab, seen by an agent under folder rules and by one
// without: a title a local page reported never reaches the first, not after a
// reload at the same path nor after the tab went to a web page.
func TestLocalPageTitleStaysOutOfARuledAgentsView(t *testing.T) {
	b, _ := secureProbe(t)
	b.adapter = &cefBrowserHost{host: &cef.Host{}}
	b.activeHandle, b.activeTabID = 1, "normal"
	b.url, b.title = b.tabs[1].URL, b.tabs[1].Title
	b.tabs[1].Private, b.tabs[1].AgentReadable = true, true // no library save
	folder := t.TempDir()
	page := filepath.Join(folder, "page.html")
	if err := os.WriteFile(page, []byte("page"), 0o600); err != nil {
		t.Fatal(err)
	}
	local := "file:///" + strings.TrimPrefix(filepath.ToSlash(page), "/")
	const web = "https://x.test/"

	agent := func(rules ...seam.PermissionRule) func(action string) string {
		authority, err := toolperm.New(toolperm.Deps{Config: localTitleConfig{}, Questions: askuser.New(),
			Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
		if err != nil {
			t.Fatal(err)
		}
		registry := tools.NewRegistry(tools.TierPolicy{})
		registry.SetPermissions(authority, nil)
		family := &browsertools.Family{ListTabs: b.listToolTabs,
			AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil },
			Navigation: func(_ context.Context, action, _ string) seam.BrowserNavigationReceipt {
				b.mu.Lock()
				defer b.mu.Unlock()
				return seam.BrowserNavigationReceipt{Action: action, Outcome: "issued", ObservedState: b.observationLocked()}
			}}
		registry.RegisterRich(tools.ToolDefinition{Name: "browser"}, family.Dispatch)
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{WorkspaceRoot: folder, OperationID: "op-1",
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}})
		return func(action string) string {
			t.Helper()
			raw, _ := json.Marshal(map[string]string{"action": action})
			got, err := registry.Run(ctx, tools.ToolCall{ID: "call", Name: "browser", Arguments: raw})
			if err != nil || got.IsError {
				t.Fatalf("%s: %+v %v", action, got, err)
			}
			return got.Content
		}
	}
	ruled := agent(seam.PermissionRule{Subject: "fs.read", Scope: "path:" + filepath.Join(folder, "other"), Agent: "*", Level: seam.PermissionDeny})
	free := agent()

	commit := func(url string) {
		b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventLoadStart})
		b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventAddress, Address: url})
	}
	title := func(text string) { b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventTitle, Title: text}) }
	check := func(step, url, title string, told bool) {
		t.Helper()
		for _, action := range []string{"list_tabs", "stop"} {
			if got := free(action); !strings.Contains(got, url) || !strings.Contains(got, title) {
				t.Errorf("%s, %s without rules: %s", step, action, got)
			}
			if got := ruled(action); !strings.Contains(got, url) || strings.Contains(got, title) != told || strings.Contains(got, `"withheld"`) {
				t.Errorf("%s, %s under rules: %s", step, action, got)
			}
		}
	}

	check("web page", "https://open.test/a", b.tabs[1].Title, true)
	commit(local)
	title("First local")
	check("local page", local, "First local", false)
	commit(local)
	check("reload before its title", local, "First local", false)
	title("Second local")
	check("reloaded", local, "Second local", false)
	commit(web)
	check("left before the new title", web, "Second local", false)
	title("Web title")
	check("web title", web, "Web title", true)
	commit(local)
	title("Third local")
	b.routeEvent(cef.Event{Handle: 1, Kind: cef.EventLoadError, LoadError: cef.LoadErrorInfo{Code: -105, URL: web}})
	check("failed web page before its title", web, "Third local", false)

	// A tab restored at a local address has the title saved with it.
	b.tabs[1] = &browserTabState{ID: "normal", Handle: 1, URL: local, Title: "Saved local", Private: true, AgentReadable: true}
	b.url, b.title = local, "Saved local"
	check("restored", local, "Saved local", false)
	commit(web)
	check("restored and left", web, "Saved local", false)
}
