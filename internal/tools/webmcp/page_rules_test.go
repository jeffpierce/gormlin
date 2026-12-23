package webmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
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

// rulesPage is one tab: what the browser process says it shows, and the page
// end of the WebMCP channel. With next, the call's page goes on to that
// address and the document there answers, while the tab still or again shows
// shown.
type rulesPage struct {
	shown, next    string
	svc            *webmcp.Service
	origin, digest string
	posts          int
	onConsent      func()
}

func (p *rulesPage) tab() (webmcp.ActiveTab, bool) {
	return webmcp.ActiveTab{Handle: 1, TabID: "t1", URL: p.shown, Title: "LOCAL TITLE", TitleFromFile: true}, true
}
func (p *rulesPage) Active() (webmcp.ActiveTab, bool)      { return p.tab() }
func (p *rulesPage) Lookup(int32) (webmcp.ActiveTab, bool) { return p.tab() }

func (p *rulesPage) say(target seam.BrowserReadContext, address, kind string, body any) {
	raw, _ := json.Marshal(body)
	p.svc.PageMessage(seam.WebMCPPageMessage{Handle: 1, Context: target, FrameURL: address, Type: kind, Body: string(raw)})
}

func (p *rulesPage) Post(_ context.Context, _ int32, target seam.BrowserReadContext, callID, body string) error {
	var host struct{ Type string }
	_ = json.Unmarshal([]byte(body), &host)
	answer := seam.WebMCPPageResult{CallID: callID, OK: true, Value: json.RawMessage(`"PAGE RESULT"`)}
	switch host.Type {
	case seam.WebMCPMsgExecute:
		p.posts++
		if p.next == "" {
			p.say(target, p.shown, seam.WebMCPMsgResult, answer)
			return nil
		}
		p.say(target, p.shown, seam.WebMCPMsgNavigating, seam.WebMCPPageNavigating{CallID: callID})
		target.ContextID = "next"
		p.say(target, p.next, seam.WebMCPMsgHello, seam.WebMCPPageHello{Secure: true})
	case seam.WebMCPMsgDocumentResponse:
		answer.Declarative = seam.WebMCPDeclarativeDocument
		p.say(target, p.next, seam.WebMCPMsgResult, answer)
	}
	return nil
}

// register makes the page at address say hello with one tool.
func (p *rulesPage) register(t *testing.T, address string) {
	t.Helper()
	target := seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c1"}
	p.say(target, address, seam.WebMCPMsgHello, seam.WebMCPPageHello{Secure: true})
	p.say(target, address, seam.WebMCPMsgTools, seam.WebMCPPageTools{Seq: 1, Tools: []seam.WebMCPPageTool{{Name: "pagetool",
		Description: "PAGE TOOL TEXT", InputSchema: json.RawMessage(`{}`), Kind: seam.WebMCPToolDeclarative}}})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		if got, err := p.svc.List(context.Background()); err == nil && len(got.Tools) == 1 {
			p.origin, p.digest = got.Origin, got.Tools[0].Digest
			return
		}
		if time.Now().After(end) {
			t.Fatal("the page's tool was not registered")
		}
	}
}

func pageURL(path string) string {
	return (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
}

// startRules opens address in a fresh browser; level "" is an agent without
// folder rules, any other is the rule for folder.
func startRules(t *testing.T, project, folder string, tier seam.PermissionTier, level seam.PermissionLevel, address string) (*rulesPage, *rulesAuthority, *sitesPalace, func(string) tools.ToolResult) {
	t.Helper()
	var rules []seam.PermissionRule
	if level != "" {
		rules = append(rules, seam.PermissionRule{Subject: "fs.read", Scope: "path:" + folder, Agent: "*", Level: level})
	}
	inner, err := toolperm.New(toolperm.Deps{Config: rulesConfig{}, Questions: askuser.New(),
		Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
	if err != nil {
		t.Fatal(err)
	}
	auth, page, palace := &rulesAuthority{Authority: inner}, &rulesPage{shown: address}, &sitesPalace{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	page.svc, err = webmcp.New(ctx, webmcp.Config{Pages: page, Tabs: page, Settings: grantedSettings{page: page}, Palace: palace,
		RedactURL: func(s string) string { return s }})
	if err != nil {
		t.Fatal(err)
	}
	page.register(t, address)
	pages := &browsertools.Family{}
	reg := tools.NewRegistry(tools.TierPolicy{})
	reg.SetPermissions(auth, nil)
	reg.MustMountFamily(tools.BrowserFamily, tools.Member{Def: browsertools.FamilyDefinition(), Handler: pages.Dispatch})
	if err := Register(reg, &Family{Host: page.svc, AgentsMayAct: func() (bool, string) { return true, "" }}); err != nil {
		t.Fatal(err)
	}
	run := tools.WithExecutionContext(ctx, tools.ExecutionContext{WorkspaceRoot: project, OperationID: "op-1",
		PermissionTier: seam.ResolvedPermissionTier{Tier: tier},
		AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "chat"}},
		EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
			return func(context.Context) error { return nil }, nil
		}})
	return page, auth, palace, func(args string) tools.ToolResult {
		t.Helper()
		got, err := reg.Run(run, tools.ToolCall{ID: "call", Name: "browser", Arguments: json.RawMessage(args)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
}

// An agent in Project mode or with folder rules cannot use the tools a local
// page offers, through the real registry and host service.
func TestFolderRulesKeepLocalPagesOutOfPageTools(t *testing.T) {
	const web, list, known = "https://example.test/", `{"action":"webmcp_list"}`, `{"action":"webmcp_call","tool":"pagetool"}`
	uses := []string{list, known, `{"action":"webmcp_call","tool":"unknown"}`, `{"action":"webmcp_call","tool":"pagetool",` +
		`"expected_context":{"browser_id":9,"frame_id":"x","renderer_id":"x","context_id":"x"}}`}
	project := t.TempDir()
	folder := filepath.Join(project, "protected 100%")
	private, open := pageURL(filepath.Join(folder, "private.html")), pageURL(filepath.Join(project, "open.html"))

	refused := func(t *testing.T, got tools.ToolResult) {
		t.Helper()
		if !got.IsError || !strings.Contains(got.Content, "local_page_closed") || !strings.Contains(got.Content, "read_page") {
			t.Errorf("not refused as a local page: %s", got.Content)
		}
		for _, leak := range []string{"file:", ".html", "private", "PAGE TOOL TEXT", "PAGE RESULT", "LOCAL TITLE", "registered"} {
			if strings.Contains(got.Content, leak) {
				t.Errorf("refusal holds %q: %s", leak, got.Content)
			}
		}
	}
	works := func(t *testing.T, got tools.ToolResult, want string) {
		t.Helper()
		if got.IsError || !strings.Contains(got.Content, want) {
			t.Errorf("want %q: %s", want, got.Content)
		}
	}

	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		answer := "" // the one answer to every use of every local page
		for _, c := range []struct{ name, held, shown string }{
			{"protected page", private, private},
			{"open page", open, open},
			{"entry of a protected page under a web page", private, web},
			{"entry of an open page under a web page", open, web},
			{"entry of a web page under a local page", web, private},
			{"entry of an open page under a protected page", open, private},
		} {
			for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
				t.Run(fmt.Sprintf("%s/%s/%s", tier, level, c.name), func(t *testing.T) {
					page, auth, _, run := startRules(t, project, folder, tier, level, c.held)
					page.shown = c.shown
					for _, use := range uses {
						got := run(use)
						refused(t, got)
						_, said, _ := strings.Cut(got.Content, ": ") // the registry puts the action's name first
						if answer == "" {
							answer = said
						}
						if said != answer {
							t.Errorf("%s answers %q, others %q", use, said, answer)
						}
					}
					if page.posts != 0 || auth.asks != 0 {
						t.Errorf("posts=%d cards=%d", page.posts, auth.asks)
					}
				})
			}
		}
		t.Run(string(tier)+"/moved to a local page at the consent", func(t *testing.T) {
			page, _, _, run := startRules(t, project, folder, tier, seam.PermissionDeny, web)
			page.onConsent = func() { page.shown = open }
			refused(t, run(known))
			if page.posts != 0 {
				t.Error("the tool ran")
			}
		})
		t.Run(string(tier)+"/next document", func(t *testing.T) {
			for _, next := range []string{private, open} {
				page, _, _, run := startRules(t, project, folder, tier, seam.PermissionDeny, web)
				page.next = next
				got := run(known)
				refused(t, got)
				if !strings.Contains(got.Content, `"effect_uncertain":true`) || page.posts != 1 {
					t.Errorf("posts=%d %s", page.posts, got.Content)
				}
			}
		})
		t.Run(string(tier)+"/web page", func(t *testing.T) {
			page, auth, _, run := startRules(t, project, folder, tier, seam.PermissionDeny, web)
			works(t, run(list), "PAGE TOOL TEXT")
			works(t, run(known), "PAGE RESULT")
			page.next = web + "answer"
			got := run(known)
			works(t, got, "PAGE RESULT")
			if strings.Contains(got.Content, "LOCAL TITLE") || auth.asks != 0 {
				t.Errorf("cards=%d %s", auth.asks, got.Content)
			}
			// A local page the tab has left is no longer held against it.
			page, _, _, run = startRules(t, project, folder, tier, seam.PermissionDeny, private)
			page.shown = web
			page.svc.RendererGone(1)
			works(t, run(list), "renderer_gone")
		})
		t.Run(string(tier)+"/no folder rules", func(t *testing.T) {
			page, _, _, run := startRules(t, project, folder, tier, "", private)
			if tier == seam.PermissionTierProject { // its own limit on file reads is enough
				refused(t, run(list))
				refused(t, run(known))
				return
			}
			works(t, run(list), "PAGE TOOL TEXT")
			works(t, run(known), "PAGE RESULT")
			page.next = open
			got := run(known)
			works(t, got, "PAGE RESULT")
			works(t, got, "LOCAL TITLE")
		})
	}
}
