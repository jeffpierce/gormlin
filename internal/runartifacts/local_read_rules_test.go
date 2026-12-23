package runartifacts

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
	"github.com/jeffpierce/gormlin/internal/tools/browser"
)

type localRules struct {
	*toolperm.Authority
	asks      int
	duringAsk func()
}

func (r *localRules) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	r.asks++
	if r.duringAsk != nil {
		r.duringAsk()
	}
	return toolperm.Decision{Allowed: true, Choice: toolperm.ChoiceOnce}, nil
}

type localConfig struct{ seam.ConfigControl }

// Exercise the registry and the browser tool with no browser or operator UI.
func TestLocalReadRules(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	commitRepository(t, root, "public")
	secret := filepath.Join(root, "hidden-folder")
	put(t, filepath.Join(secret, "x.txt"), "before")
	put(t, filepath.Join(root, "alias", "x.txt"), "before")
	gitTest(t, root, "add", "hidden-folder/x.txt", "alias/x.txt")
	gitTest(t, root, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qm", "changes")
	put(t, filepath.Join(secret, "x.txt"), "protected")
	if err := os.Rename(filepath.Join(root, "alias"), filepath.Join(root, "aside")); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, secret, filepath.Join(root, "alias"))
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		for _, route := range []string{"new_tab"} {
			for _, test := range []string{"deny", "link", "ask", "allow", "none", "tool", "both", "tie", "no_conversation", "swap"} {
				t.Run(string(tier)+"/"+route+"/"+test, func(t *testing.T) {
					path := "hidden-folder/x.txt"
					if test == "link" {
						path = "alias/x.txt"
					}
					absolute := filepath.Join(root, path)
					name, action, opened := "browser", route, false
					var rules []seam.PermissionRule
					add := func(subject string, level seam.PermissionLevel) {
						rules = append(rules, seam.PermissionRule{Subject: subject, Scope: "path:" + secret, Agent: "*", Level: level})
					}
					wantAsk, deny := 0, false
					switch test {
					case "deny", "link":
						add("fs", seam.PermissionDeny)
						deny = true
					case "tool":
						add(name+"."+action, seam.PermissionDeny)
						add("fs.read", seam.PermissionAlwaysAllow)
						deny = true
					case "ask", "both", "no_conversation":
						add("fs.read", seam.PermissionAsk)
						wantAsk = 1
						if test == "both" {
							add(name, seam.PermissionAsk)
						}
						if test == "no_conversation" {
							deny = true
							wantAsk = 0
						}
					case "swap":
						add("fs.read", seam.PermissionAsk)
						wantAsk, deny = 1, true
					case "allow":
						add("fs", seam.PermissionDeny)
						add("fs.read", seam.PermissionAlwaysAllow)
					case "tie":
						add("fs.read", seam.PermissionAsk)
						add("fs.read", seam.PermissionDeny)
						deny = true
					}
					a, err := toolperm.New(toolperm.Deps{Questions: askuser.New(), Config: localConfig{}, Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
					if err != nil {
						t.Fatal(err)
					}
					auth := &localRules{Authority: a}
					if test == "swap" {
						auth.duringAsk = func() {
							if err := os.Rename(absolute, absolute+".old"); err != nil {
								t.Error(err)
								return
							}
							if err := os.WriteFile(absolute, []byte("replacement"), 0600); err != nil {
								t.Error(err)
							}
						}
						t.Cleanup(func() {
							if err := os.Rename(absolute+".old", absolute); err != nil {
								t.Error(err)
							}
						})
					}
					reg := tools.NewRegistry(tools.TierPolicy{SecurityRules: func() []seam.PermissionRule { return rules }})
					reg.SetPermissions(auth, nil)
					args := map[string]any{"action": action, "intent": "test"}
					args["url"] = "file:///" + strings.TrimLeft(filepath.ToSlash(absolute), "/")
					var gate func(string, bool) (*localfile.Opened, error)
					f := &browser.Family{AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }, GuardFileNavigation: func(_ context.Context, g func(string, bool) (*localfile.Opened, error)) { gate = g }, NewTab: func(_ context.Context, url string) browser.TabCreationReceipt {
						opened = true
						if gate != nil {
							file, err := gate(url, false)
							if err != nil {
								return browser.TabCreationReceipt{Outcome: "failed"}
							}
							if file != nil {
								file.Close()
							}
						}
						return browser.TabCreationReceipt{Outcome: "issued"}
					}}
					reg.RegisterRich(tools.ToolDefinition{Name: name}, f.Dispatch)
					e := tools.ExecutionContext{OperationID: "op", WorkspaceRoot: root, PermissionTier: seam.ResolvedPermissionTier{Tier: tier}, AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "chat"}}, EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
						return func(context.Context) error { return nil }, nil
					}}
					if test == "no_conversation" {
						e.AcceptedOrigin = &seam.AcceptedOrigin{}
					}
					raw, _ := json.Marshal(args)
					got, err := reg.Run(tools.WithExecutionContext(context.Background(), e), tools.ToolCall{ID: "call", Name: name, Arguments: raw})
					if err != nil || got.IsError != deny || auth.asks != wantAsk || opened == deny || deny && !strings.Contains(got.Content, tools.CodeToolPermissionDenied) || test == "link" && strings.Contains(got.Content, "hidden-folder") {
						t.Fatalf("opened=%v asked=%d error=%v result=%.180s err=%v", opened, auth.asks, got.IsError, got.Content, err)
					}
				})
			}
		}
	}
}
