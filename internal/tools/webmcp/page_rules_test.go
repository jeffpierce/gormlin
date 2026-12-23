package webmcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

type rulesConfig struct{ seam.ConfigControl }

type rulesAuthority struct {
	*toolperm.Authority
	asks int
}

func (a *rulesAuthority) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	a.asks++
	return toolperm.Decision{Choice: toolperm.ChoiceOnce, Allowed: true}, nil
}

// grantedSettings holds a stored Always allow for the page's one tool, so no
// site-tool prompt opens. onConsent runs where a call looks its consent up.
type grantedSettings struct {
	webmcp.Settings
	page *rulesPage
}

func (g grantedSettings) Read(_ string, v any) (bool, error) {
	if g.page.onConsent != nil {
		g.page.onConsent()
	}
	raw, err := json.Marshal(map[string]any{g.page.origin: map[string]any{"tools": map[string]any{
		"pagetool": map[string]any{"decision": "allow", "digest": g.page.digest}}}})
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, v)
}
func (grantedSettings) ReadStored(string, any) (bool, error)   { return false, nil }
func (grantedSettings) ReadOverride(string, any) (bool, error) { return false, nil }

type noPalace struct{ webmcp.Palace }

func (noPalace) CreateDatabase(context.Context, seam.PalaceDatabaseCreate) (seam.PalaceDatabaseCreateReceipt, error) {
	return seam.PalaceDatabaseCreateReceipt{}, errors.New("no palace")
}

// rulesPage is one tab: what the browser process says it shows, and the page
// end of the WebMCP channel.
type rulesPage struct {
	shown          string
	svc            *webmcp.Service
	origin, digest string
	posts          int
	onPost         func()
	onConsent      func()
}

func (p *rulesPage) tab() (webmcp.ActiveTab, bool) {
	return webmcp.ActiveTab{Handle: 1, TabID: "t1", URL: p.shown}, true
}
func (p *rulesPage) Active() (webmcp.ActiveTab, bool)      { return p.tab() }
func (p *rulesPage) Lookup(int32) (webmcp.ActiveTab, bool) { return p.tab() }

func (p *rulesPage) Post(_ context.Context, handle int32, target seam.BrowserReadContext, callID, _ string) error {
	p.posts++
	if p.onPost != nil {
		p.onPost()
	}
	body, _ := json.Marshal(seam.WebMCPPageResult{CallID: callID, OK: true, Value: json.RawMessage(`"PAGE RESULT"`)})
	p.svc.PageMessage(seam.WebMCPPageMessage{Handle: handle, Context: target, FrameURL: p.shown, Type: seam.WebMCPMsgResult, Body: string(body)})
	return nil
}

func (p *rulesPage) document(ctx context.Context) (browsertools.DocumentIdentity, error) {
	return browsertools.DocumentIdentity{URL: p.shown, Document: p.shown,
		FileRun: string(tools.ExecutionContextFrom(ctx).OperationID), ObservedAt: time.Now()}, nil
}

// register makes the page at address say hello with one tool.
func (p *rulesPage) register(t *testing.T, address, contextID string) {
	t.Helper()
	target := seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: contextID}
	list, _ := json.Marshal(seam.WebMCPPageTools{Seq: 1, Tools: []seam.WebMCPPageTool{{Name: "pagetool",
		Description: "PAGE TOOL TEXT", InputSchema: json.RawMessage(`{}`), Kind: seam.WebMCPToolImperative}}})
	p.svc.PageMessage(seam.WebMCPPageMessage{Handle: 1, Context: target, FrameURL: address, Type: seam.WebMCPMsgHello, Body: `{"secure":true}`})
	p.svc.PageMessage(seam.WebMCPPageMessage{Handle: 1, Context: target, FrameURL: address, Type: seam.WebMCPMsgTools, Body: string(list)})
	waitFor(t, func() bool {
		got, err := p.svc.List(context.Background())
		if err != nil || len(got.Tools) != 1 {
			return false
		}
		p.origin, p.digest = got.Origin, got.Tools[0].Digest
		return true
	})
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}

type fixedSites struct {
	*webmcp.Service
	sites []webmcp.SiteSummary
}

func (h fixedSites) Sites(context.Context, string, int) (webmcp.SitesResult, error) {
	return webmcp.SitesResult{Sites: h.sites, Total: len(h.sites)}, nil
}

func pageURL(path string) string {
	return (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
}

// webmcp_list and webmcp_call are held to the folder rules of the page they
// use, in read_page's words, through the real registry and host service.
func TestFolderRulesDecideThePageOfListAndCall(t *testing.T) {
	const list, call, read = `{"action":"webmcp_list"}`, `{"action":"webmcp_call","tool":"pagetool"}`, `{"action":"read_page"}`
	const web = "https://example.test/"
	project := t.TempDir()
	folder := filepath.Join(project, "protected 100%")
	file, open := filepath.Join(folder, "private.html"), filepath.Join(project, "open.html")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, open} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		// start opens address in a fresh browser under level for the folder.
		start := func(t *testing.T, level seam.PermissionLevel, address string) (*rulesPage, *rulesAuthority, []seam.PermissionRule, func(string) tools.ToolResult) {
			t.Helper()
			rules := []seam.PermissionRule{{Subject: "fs.read", Scope: "path:" + folder, Agent: "*", Level: level}}
			inner, err := toolperm.New(toolperm.Deps{Config: rulesConfig{}, Questions: askuser.New(),
				Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
			if err != nil {
				t.Fatal(err)
			}
			auth, page := &rulesAuthority{Authority: inner}, &rulesPage{shown: address}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			t.Cleanup(cancel)
			page.svc, err = webmcp.New(ctx, webmcp.Config{Pages: page, Tabs: page, Settings: grantedSettings{page: page}, Palace: noPalace{},
				RedactURL: func(s string) string { return s }})
			if err != nil {
				t.Fatal(err)
			}
			page.register(t, address, "c1")
			pages := &browsertools.Family{Document: page.document}
			slash := func(path string) string { return "file:///" + strings.TrimPrefix(filepath.ToSlash(path), "/") }
			host := fixedSites{Service: page.svc, sites: []webmcp.SiteSummary{{Origin: slash(file)}, {Origin: "file:///share/lost-server.html"}, {Origin: slash(open)}, {Origin: "https://example.test"}}}
			reg := tools.NewRegistry(tools.TierPolicy{})
			reg.SetPermissions(auth, nil)
			reg.MustMountFamily(tools.BrowserFamily, tools.Member{Def: browsertools.FamilyDefinition(), Handler: pages.Dispatch})
			if err := Register(reg, &Family{Host: host, AgentsMayAct: func() (bool, string) { return true, "" }, GuardPage: pages.GuardPageTools}); err != nil {
				t.Fatal(err)
			}
			run := tools.WithExecutionContext(ctx, tools.ExecutionContext{WorkspaceRoot: project, OperationID: "op-1",
				PermissionTier: seam.ResolvedPermissionTier{Tier: tier},
				AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "chat"}},
				EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
					return func(context.Context) error { return nil }, nil
				}})
			return page, auth, rules, func(args string) tools.ToolResult {
				t.Helper()
				got, err := reg.Run(run, tools.ToolCall{ID: "call", Name: "browser", Arguments: json.RawMessage(args)})
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
		}
		refused := func(t *testing.T, got tools.ToolResult) {
			t.Helper()
			if !got.IsError || !strings.Contains(got.Content, tools.CodeToolPermissionDenied) {
				t.Fatalf("not refused by the rules: %+v", got)
			}
			for _, leak := range []string{"private.html", "PAGE TOOL TEXT", "PAGE RESULT"} {
				if strings.Contains(got.Content, leak) {
					t.Fatalf("refusal holds %q: %s", leak, got.Content)
				}
			}
		}
		works := func(t *testing.T, got tools.ToolResult, want string) {
			t.Helper()
			if got.IsError || !strings.Contains(got.Content, want) {
				t.Fatalf("want %q: %+v", want, got)
			}
		}

		t.Run(string(tier)+"/deny", func(t *testing.T) {
			page, auth, _, run := start(t, seam.PermissionDeny, pageURL(file))
			words := run(read)
			refused(t, words)
			for _, action := range []string{list, call} {
				got := run(action)
				refused(t, got)
				if got.Content != words.Content {
					t.Fatalf("%s answers %q, read_page %q", action, got.Content, words.Content)
				}
			}
			if page.posts != 0 || auth.asks != 0 {
				t.Fatalf("posts=%d asks=%d", page.posts, auth.asks)
			}
		})
		t.Run(string(tier)+"/ask", func(t *testing.T) {
			page, auth, _, run := start(t, seam.PermissionAsk, pageURL(file))
			works(t, run(list), "PAGE TOOL TEXT")
			if auth.asks != 1 {
				t.Fatalf("list showed %d cards", auth.asks)
			}
			works(t, run(call), "PAGE RESULT")
			if auth.asks != 2 || page.posts != 1 {
				t.Fatalf("after the call: cards=%d posts=%d", auth.asks, page.posts)
			}
		})
		t.Run(string(tier)+"/allowed", func(t *testing.T) {
			page, auth, _, run := start(t, seam.PermissionDeny, pageURL(open))
			works(t, run(list), "PAGE TOOL TEXT")
			works(t, run(call), "PAGE RESULT")
			if auth.asks != 0 || page.posts != 1 {
				t.Fatalf("cards=%d posts=%d", auth.asks, page.posts)
			}
		})
		// The tab already shows a web page; the registry still holds the
		// protected page's tools, so that page is what the action would use.
		t.Run(string(tier)+"/registry still on the protected page", func(t *testing.T) {
			page, _, _, run := start(t, seam.PermissionDeny, pageURL(file))
			page.shown = web
			refused(t, run(list))
			refused(t, run(call))
			if page.posts != 0 {
				t.Fatal("the protected page's tool ran")
			}
		})
		t.Run(string(tier)+"/denied at the consent", func(t *testing.T) {
			page, _, rules, run := start(t, seam.PermissionAlwaysAllow, pageURL(file))
			page.onConsent = func() { rules[0].Level = seam.PermissionDeny }
			refused(t, run(call))
			if page.posts != 0 {
				t.Fatal("the tool ran on a page denied by then")
			}
		})
		t.Run(string(tier)+"/moved during the call", func(t *testing.T) {
			page, _, _, run := start(t, seam.PermissionDeny, web)
			page.onPost = func() { page.shown = pageURL(file) }
			refused(t, run(call))
			if page.posts != 1 {
				t.Fatalf("posts=%d", page.posts)
			}
		})
		t.Run(string(tier)+"/sites", func(t *testing.T) {
			_, auth, rules, run := start(t, seam.PermissionDeny, web)
			for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
				rules[0].Level = level
				got := run(`{"action":"webmcp_sites"}`)
				works(t, got, "open.html")
				works(t, got, "https://example.test")
				works(t, got, `"withheld":`)
				if strings.Contains(got.Content, "private.html") || auth.asks != 0 ||
					os.PathSeparator == '\\' && strings.Contains(got.Content, "lost-server") {
					t.Fatalf("%s: asks=%d %s", level, auth.asks, got.Content)
				}
			}
		})
	}
}
