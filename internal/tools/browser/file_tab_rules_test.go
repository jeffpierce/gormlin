package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type fileRulesConfig struct{ seam.ConfigControl }
type fileRules struct {
	*toolperm.Authority
	asks int
	swap func()
}

func (a *fileRules) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	a.asks++
	if a.swap != nil {
		a.swap()
	}
	return toolperm.Decision{Choice: toolperm.ChoiceOnce, Allowed: true}, nil
}
func TestFileTabRules(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		t.Run(string(tier), func(t *testing.T) {
			fx := newFileTabFixture(t)
			folder := filepath.Join(fx.project, "protected")
			page := filepath.Join(folder, "private.html")
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(page, []byte("private"), 0600); err != nil {
				t.Fatal(err)
			}
			url := fileTabURL(page)
			rules := []seam.PermissionRule{{Subject: "fs.read", Scope: "path:" + folder, Agent: "*", Level: seam.PermissionDeny}}
			a, err := toolperm.New(toolperm.Deps{Config: fileRulesConfig{}, Questions: askuser.New(), Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
			if err != nil {
				t.Fatal(err)
			}
			auth := &fileRules{Authority: a}
			r := tools.NewRegistry(tools.TierPolicy{})
			r.SetPermissions(auth, nil)
			bound := url
			var gate func(string, bool) (*localfile.Opened, error)
			issued := 0
			f := &Family{Document: showing(&bound), DOM: documentDOM{bound: &bound, fixedSnapshotDOM: fixedSnapshotDOM{text: "SECRET TEXT"}}, Snapshots: readsnap.New(readsnap.Options{}), Host: documentCaptureHost{bound: &bound}, Objects: &objects.Store{Root: filepath.Join(t.TempDir(), "objects")},
				GuardFileNavigation: func(_ context.Context, g func(string, bool) (*localfile.Opened, error)) { gate = g },
				AdmitMutation:       func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil },
				Navigation: func(context.Context, string, string) seam.BrowserNavigationReceipt {
					issued++
					return seam.BrowserNavigationReceipt{Outcome: "issued"}
				},
				ListTabs: activeTab(url)}
			r.RegisterRich(tools.ToolDefinition{Name: "browser"}, f.Dispatch)
			ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{WorkspaceRoot: fx.project, OperationID: "op-1", PermissionTier: seam.ResolvedPermissionTier{Tier: tier}, AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "chat"}}, EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
				return func(context.Context) error { return nil }, nil
			}})
			run := func(action string, deny bool) {
				t.Helper()
				args := map[string]string{"action": action}
				if action == "navigate" {
					args["url"] = url
				}
				raw, _ := json.Marshal(args)
				got, err := r.Run(ctx, tools.ToolCall{ID: "call", Name: "browser", Arguments: raw})
				if err != nil || got.IsError != deny || deny && (!strings.Contains(got.Content, tools.CodeToolPermissionDenied) || strings.Contains(got.Content, "private.html") || strings.Contains(got.Content, "SECRET TEXT")) {
					t.Fatalf("%s: %+v err=%v", action, got, err)
				}
			}
			for _, action := range []string{"read_page", "screenshot", "click_selector", "reload"} {
				run(action, true)
			}
			if issued != 0 {
				t.Fatal("reloaded denied file")
			}
			// The protected tab is listed without its name, and does not hold the tab.
			for _, level := range []seam.PermissionLevel{seam.PermissionAsk, seam.PermissionDeny} {
				rules[0].Level = level
				got, err := r.Run(ctx, tools.ToolCall{ID: "call", Name: "browser", Arguments: json.RawMessage(`{"action":"list_tabs"}`)})
				if err != nil || got.IsError || strings.Contains(got.Content, "private.html") || !strings.Contains(got.Content, `"withheld"`) || auth.asks != 0 {
					t.Fatalf("list_tabs under %s: %+v err=%v asks=%d", level, got, err, auth.asks)
				}
			}
			if got, err := r.Run(ctx, tools.ToolCall{ID: "call", Name: "browser", Arguments: json.RawMessage(`{"action":"navigate","url":"https://example.test/"}`)}); err != nil || got.IsError || issued != 1 {
				t.Fatalf("could not leave a protected page: %+v err=%v", got, err)
			}
			bound = "https://example.test/"
			run("navigate", true)
			f.DOM = documentDOM{bound: &bound, next: url, fixedSnapshotDOM: fixedSnapshotDOM{text: "SECRET TEXT"}}
			run("read_page", true) // moved during the walk
			bound = "https://example.test/"
			f.Host = documentCaptureHost{bound: &bound, next: url}
			run("screenshot", true)
			if _, err := os.Stat(f.Objects.Root); !os.IsNotExist(err) {
				t.Fatal("capture was stored")
			}
			bound = "https://example.test/"
			run("reload", false)
			if gate == nil {
				t.Fatal("no file gate")
			}
			for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
				rules[0].Level = level
				for _, resource := range []bool{true, false} {
					file, err := gate(url, resource)
					if file != nil || err == nil || auth.asks != 0 || strings.Contains(err.Error(), "private.html") || level == seam.PermissionAsk && !strings.Contains(err.Error(), "by name") {
						t.Fatalf("%s callback: %v %v asks=%d", level, file, err, auth.asks)
					}
				}
				run("read_page", true) // delayed redirect refusal
			}
			t.Run("blocked_contents", func(t *testing.T) {
				rules[0].Level = seam.PermissionDeny
				defer func() { rules[0].Level = seam.PermissionAsk }()
				nav := f.Navigation
				defer func() { f.Navigation = nav }()
				f.Navigation = func(context.Context, string, string) seam.BrowserNavigationReceipt {
					for range 2 {
						if opened, err := gate(url, true); opened != nil || err == nil {
							t.Fatal("protected content loaded")
						}
					}
					return seam.BrowserNavigationReceipt{Outcome: "issued"}
				}
				got, err := r.Run(ctx, tools.ToolCall{ID: "inside", Name: "browser", Arguments: json.RawMessage(`{"action":"navigate","url":"https://example.test/"}`)})
				if err != nil || got.IsError || !strings.Contains(got.Content, "issued") || !strings.Contains(got.Content, "2 requests") || !strings.Contains(got.Content, "blocked by the operator's rules") || strings.Contains(got.Content, "private.html") {
					t.Errorf("navigation result: %.550s err=%v", got.Content, err)
				}
			})
			dir, err := gate(fileTabURL(fx.project), false)
			if err != nil || dir == nil {
				t.Fatal(err)
			}
			listing, err := dir.List()
			dir.Close()
			if err != nil || len(listing.Entries) != 0 || listing.Notice != "1 entry is closed to this agent by the operator's permission rules and left out." {
				t.Fatalf("listed protected entry: %+v %v", listing, err)
			}
			run("navigate", false)
			opened, err := gate(url, false)
			if err != nil || opened == nil {
				t.Fatal(err)
			}
			opened.Close()
			bound = url
			run("read_page", false)
			run("screenshot", false)
			if auth.asks != 3 {
				t.Fatalf("got %d cards for three calls", auth.asks)
			}
			f.DOM = documentDOM{bound: &bound, fixedSnapshotDOM: fixedSnapshotDOM{text: "SECRET TEXT"}}
			for _, deny := range []bool{false, true} {
				name := "ask_to_open"
				if deny {
					name = "open_to_deny"
				}
				t.Run(name, func(t *testing.T) {
					old := auth.asks
					defer func() {
						auth.asks = old
						bound = url
						rules[0].Level = seam.PermissionAsk
						f.Document = showing(&bound)
					}()
					from, to := url, "https://example.test/open"
					if deny {
						from, to = to, from
						rules[0].Level = seam.PermissionDeny
					}
					bound = from
					spy := &ruleWalk{documentDOM: f.DOM.(documentDOM)}
					f.DOM = spy
					defer func() { f.DOM = spy.documentDOM }()
					looks := 0
					f.Document = func(ctx context.Context) (DocumentIdentity, error) {
						looks++
						if looks == 2 {
							bound = to
						}
						d, _ := showing(&bound)(ctx)
						// A replacement first discovered at observation time, as in CEF.
						if !deny && looks == 2 {
							d.Replaced = []ReplacedFile{{URL: from, At: d.ObservedAt}}
						}
						return d, nil
					}
					got, err := r.Run(ctx, tools.ToolCall{ID: "call", Name: "browser", Arguments: json.RawMessage(`{"action":"read_page"}`)})
					if deny && spy.walked {
						t.Error("walked before checking the replacement")
					}
					if err != nil || got.IsError != deny || strings.Contains(got.Content, "SECRET TEXT") == deny || !deny && (!strings.Contains(got.Content, to) || auth.asks-old != 1) || deny && !strings.Contains(got.Content, tools.CodeToolPermissionDenied) {
						t.Fatalf("looks=%d asks=%d denied=%v returned text=%v new URL=%v err=%v", looks, auth.asks-old, got.IsError, strings.Contains(got.Content, "SECRET TEXT"), strings.Contains(got.Content, to), err)
					}
				})
			}
			t.Run("already_left", func(t *testing.T) {
				old := auth.asks
				defer func() { auth.asks = old; bound = url; f.Document = showing(&bound) }()
				bound = "https://example.test/open"
				first := true
				f.Document = func(ctx context.Context) (DocumentIdentity, error) {
					d, _ := showing(&bound)(ctx)
					if first {
						first = false
						d.Replaced = []ReplacedFile{{URL: url, At: d.ObservedAt}}
					}
					return d, nil
				}
				got, err := r.Run(ctx, tools.ToolCall{ID: "call", Name: "browser", Arguments: json.RawMessage(`{"action":"read_page"}`)})
				if err != nil || got.IsError || auth.asks != old {
					t.Fatalf("stale cards=%d denied=%v err=%v", auth.asks-old, got.IsError, err)
				}
			})
			auth.swap = func() {
				if err := os.Rename(folder, folder+"-old"); err != nil {
					t.Error(err)
					return
				}
				if err := os.Mkdir(folder, 0700); err != nil {
					t.Error(err)
					return
				}
				if err := os.WriteFile(page, []byte("replacement"), 0600); err != nil {
					t.Error(err)
				}
			}
			run("read_page", true)
		})
	}
}

type ruleWalk struct {
	documentDOM
	walked bool
}

func (w *ruleWalk) ExtractPage(ctx context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	w.walked = true
	return w.documentDOM.ExtractPage(ctx, req)
}
