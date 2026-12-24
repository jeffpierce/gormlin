package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// protectedTab is a run under one path rule whose tab shows a protected page.
type protectedTab struct {
	f       *Family
	auth    *fileRules
	project string
	folder  string // protected
	url     string // the protected page
	gate    func(string, bool) (*localfile.Opened, error)
	run     func(args map[string]string) tools.ToolResult
}

func newProtectedTab(t *testing.T, level seam.PermissionLevel) *protectedTab {
	t.Helper()
	p := &protectedTab{project: newFileTabFixture(t).project}
	p.folder = filepath.Join(p.project, "protected")
	page := filepath.Join(p.folder, "private.html")
	if err := os.Mkdir(p.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.url = fileTabURL(page)
	rules := []seam.PermissionRule{{Subject: "fs.read", Scope: "path:" + p.folder, Agent: "*", Level: level}}
	authority, err := toolperm.New(toolperm.Deps{Config: fileRulesConfig{}, Questions: askuser.New(),
		Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
	if err != nil {
		t.Fatal(err)
	}
	p.auth = &fileRules{Authority: authority}
	registry := tools.NewRegistry(tools.TierPolicy{})
	registry.SetPermissions(p.auth, nil)
	shown := p.url
	p.f = &Family{Document: showing(&shown), ListTabs: activeTab(p.url),
		GuardFileNavigation: func(_ context.Context, g func(string, bool) (*localfile.Opened, error)) { p.gate = g },
		AdmitMutation:       func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }}
	registry.RegisterRich(tools.ToolDefinition{Name: "browser"}, p.f.Dispatch)
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{WorkspaceRoot: p.project, OperationID: "op-1",
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
		AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "chat"}},
		EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
			return func(context.Context) error { return nil }, nil
		}})
	p.run = func(args map[string]string) tools.ToolResult {
		t.Helper()
		raw, _ := json.Marshal(args)
		result, err := registry.Run(ctx, tools.ToolCall{ID: "call", Name: "browser", Arguments: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	return p
}

// issued is a receipt that still names the page the tab showed before.
func (p *protectedTab) issued(action string) seam.BrowserNavigationReceipt {
	return seam.BrowserNavigationReceipt{Action: action, Outcome: "issued",
		ObservedState: seam.BrowserObservation{URL: p.url, Title: "PRIVATE TITLE"}}
}

func leaks(content string) bool {
	return strings.Contains(content, "private.html") || strings.Contains(content, "PRIVATE TITLE")
}

var protectedLevels = []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk}

// A slow page leaves the old one on screen when the receipt is written. The
// navigation went out, so it is reported, without naming the protected page.
func TestLeavingAProtectedPageIsReportedAsIssued(t *testing.T) {
	for _, level := range protectedLevels {
		p := newProtectedTab(t, level)
		p.f.Navigation = func(_ context.Context, action, _ string) seam.BrowserNavigationReceipt { return p.issued(action) }
		p.f.CloseTab = func(_ context.Context, id string) TabChangeReceipt {
			home := p.issued("home") // closing the last tab sends it home
			return TabChangeReceipt{Action: "close_tab", TabID: id, Outcome: "issued", Navigation: &home}
		}
		for _, args := range []map[string]string{{"action": "navigate", "url": "https://slow.test/"}, {"action": "home"},
			{"action": "stop"}, {"action": "close_tab", "tab_id": "t9"}} {
			got := p.run(args)
			if got.IsError || leaks(got.Content) || p.auth.asks != 0 ||
				!strings.Contains(got.Content, `"outcome":"issued"`) || !strings.Contains(got.Content, `"withheld":"This tab shows`) {
				t.Errorf("%s under %s: %+v asks=%d", args["action"], level, got, p.auth.asks)
			}
		}
	}
}

// Back and Forward leave the page on screen. What counts is the page they go
// to, which the navigation gate decides.
func TestBackAndForwardAreDecidedByThePageTheyGoTo(t *testing.T) {
	for _, level := range protectedLevels {
		for _, action := range []string{"back", "forward"} {
			p := newProtectedTab(t, level)
			open := filepath.Join(p.project, "open.html")
			if err := os.WriteFile(open, []byte("open"), 0o600); err != nil {
				t.Fatal(err)
			}
			destination, issued := fileTabURL(open), 0
			p.f.Navigation = func(context.Context, string, string) seam.BrowserNavigationReceipt {
				issued++
				receipt := p.issued(action)
				if file, err := p.gate(destination, false); err == nil {
					file.Close()
					receipt.ObservedState = seam.BrowserObservation{URL: destination, Title: "OPEN TITLE"}
				}
				return receipt
			}
			if got := p.run(map[string]string{"action": action}); got.IsError || issued != 1 || !strings.Contains(got.Content, destination) || !strings.Contains(got.Content, "OPEN TITLE") {
				t.Errorf("%s to an open page under %s: %+v issued=%d", action, level, got, issued)
			}
			destination = p.url
			if got := p.run(map[string]string{"action": action}); !got.IsError || leaks(got.Content) || p.auth.asks != 0 {
				t.Errorf("%s to a protected page under %s: %+v asks=%d", action, level, got, p.auth.asks)
			}
		}
	}
}
