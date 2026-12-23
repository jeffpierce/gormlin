package runartifacts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/browser"
	reviewtool "github.com/jeffpierce/gormlin/internal/tools/review"
	"github.com/jeffpierce/gormlin/internal/workspace"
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
type localPublisher struct {
	published bool
	extra     string
}

func (p *localPublisher) Publish(ctx context.Context, _ seam.DAGWorkerIdentity, root string, req review.PublishRequest) (review.Proposal, error) {
	if p.extra != "" {
		req.Paths = append(req.Paths, p.extra)
	}
	snap, err := review.Capture(ctx, root, req.Paths)
	p.published = err == nil
	return review.Proposal{Snapshot: snap}, err
}

// Exercise the registry and real file readers with no browser or operator UI.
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
	head := headOf(t, root)
	put(t, filepath.Join(secret, "x.txt"), "protected")
	if err := os.Rename(filepath.Join(root, "alias"), filepath.Join(root, "aside")); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, secret, filepath.Join(root, "alias"))
	// The same project under another name: a review resolves it to its real one.
	otherName := strings.ToUpper(root)
	if runtime.GOOS != "windows" {
		otherName = filepath.Join(t.TempDir(), "project")
		linkFolder(t, root, otherName)
	}
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		for _, route := range []string{"new_tab", "review_publish", "file", "workspace", "commit"} {
			for _, test := range []string{"deny", "link", "ask", "allow", "none", "tool", "both", "tie", "no_conversation", "swap", "expanded", "other_name"} {
				if (test == "expanded" || test == "other_name") && route != "review_publish" {
					continue
				}
				t.Run(string(tier)+"/"+route+"/"+test, func(t *testing.T) {
					path := "hidden-folder/x.txt"
					if test == "link" {
						path = "alias/x.txt"
					}
					absolute := filepath.Join(root, path)
					name, action := "dag", route
					if route == "new_tab" {
						name = "browser"
					} else if route != "review_publish" {
						action = "run_artifacts_publish"
					}
					var rules []seam.PermissionRule
					add := func(subject string, level seam.PermissionLevel) {
						rules = append(rules, seam.PermissionRule{Subject: subject, Scope: "path:" + secret, Agent: "*", Level: level})
					}
					wantAsk, deny := 0, false
					switch test {
					case "deny", "link", "expanded":
						add("fs", seam.PermissionDeny)
						deny = true
					case "tool":
						add(name+"."+action, seam.PermissionDeny)
						add("fs.read", seam.PermissionAlwaysAllow)
						deny = true
					case "ask", "both", "no_conversation", "other_name":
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
					publisher := &localPublisher{}
					store := &Store{objects: objects.Store{Root: filepath.Join(t.TempDir(), "objects")}, sources: &keptSources{}}
					var handler tools.RichHandler
					switch route {
					case "new_tab":
						args["url"] = "file:///" + strings.TrimLeft(filepath.ToSlash(absolute), "/")
						var gate func(string, bool) (*localfile.Opened, error)
						f := &browser.Family{AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }, GuardFileNavigation: func(_ context.Context, g func(string, bool) (*localfile.Opened, error)) { gate = g }, NewTab: func(_ context.Context, url string) browser.TabCreationReceipt {
							publisher.published = true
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
						handler = f.Dispatch
					case "review_publish":
						args["paths"] = []string{path}
						if test == "expanded" {
							// A worktree review includes changes the caller didn't list.
							publisher.extra = path
							args["paths"] = []string{"notes.txt"}
						}
						project := root
						if test == "other_name" {
							project = otherName
						}
						handler = func(ctx context.Context, c tools.ToolCall) (tools.ToolResult, error) {
							args["action"] = "publish"
							c.Arguments, _ = json.Marshal(args)
							return reviewtool.Handler(publisher, workspace.Root{Path: project}, tools.TierPolicy{})(ctx, c)
						}
					default:
						req := seam.RunArtifactPublishCommand{Files: []seam.RunArtifactFileInput{{LocationIntent: "outside", Path: filepath.Join(root, "notes.txt")}}}
						if route == "file" {
							req.Files = append(req.Files, seam.RunArtifactFileInput{LocationIntent: "outside", Path: absolute})
						} else if route == "workspace" {
							req.Files = append(req.Files, seam.RunArtifactFileInput{LocationIntent: "workspace", Repository: root, Path: path})
						} else {
							req.Commits = []seam.RunArtifactCommitInput{{Repository: root, Commit: head, Paths: []string{path}}}
						}
						handler = func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
							_, err := store.captureVersions(ctx, seam.RunArtifactCaller{}, req)
							publisher.published = err == nil
							return tools.TextResult("captured"), err
						}
					}
					reg.RegisterRich(tools.ToolDefinition{Name: name}, handler)
					e := tools.ExecutionContext{OperationID: "op", WorkspaceRoot: root, PermissionTier: seam.ResolvedPermissionTier{Tier: tier}, AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "chat"}}, EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
						return func(context.Context) error { return nil }, nil
					}}
					if test == "no_conversation" {
						e.AcceptedOrigin = &seam.AcceptedOrigin{}
					}
					raw, _ := json.Marshal(args)
					got, err := reg.Run(tools.WithExecutionContext(context.Background(), e), tools.ToolCall{ID: "call", Name: name, Arguments: raw})
					if err != nil || got.IsError != deny || auth.asks != wantAsk || publisher.published == deny || deny && !strings.Contains(got.Content, tools.CodeToolPermissionDenied) || (test == "link" || test == "expanded") && strings.Contains(got.Content, "hidden-folder") {
						t.Fatalf("published=%v asked=%d error=%v result=%.180s err=%v", publisher.published, auth.asks, got.IsError, got.Content, err)
					}
					if deny {
						if _, err := os.Stat(store.objects.Root); !os.IsNotExist(err) {
							t.Error("earlier artifact stored before refusal")
						}
					}
				})
			}
		}
	}
}
