package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	fstools "github.com/jeffpierce/gormlin/internal/tools/fs"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

const otherBody = "OTHER FOLDER BYTES inside"

// decidedFixture is a project whose folder a is what every call names. other
// (in the project), added (added by a rule) and outside have the same files.
// duringAsk runs while the operator is asked, afterDecision once the call is
// decided and before the tool opens anything.
type decidedFixture struct {
	t                        testing.TB
	project, added, outside  string
	rules                    []seam.PermissionRule
	registry                 *tools.Registry
	authority                askingRules
	asked                    int
	duringAsk, afterDecision func()
	// beforeRules runs once, when a call is about to be matched with the rules.
	beforeRules func()
	// whileJudged runs before every match with the rules, what it returns after.
	whileJudged func() func()
	// tier and agent make the calls; Project and none when not set.
	tier  seam.PermissionTier
	agent seam.OpaqueID
	grant *seam.OperatorGrantSnapshot
	// approve answers for a delete outside the project. decideOnly ends a call
	// once it is decided.
	approve    func(context.Context, toolperm.ExactEffect, func(context.Context) error) error
	decideOnly bool
}

type noConfig struct{ seam.ConfigControl }

type askingRules struct {
	*toolperm.Authority
	f *decidedFixture
}

func (a askingRules) Evaluate(req toolperm.Request) toolperm.Verdict {
	if hook := a.f.beforeRules; hook != nil {
		a.f.beforeRules = nil
		hook()
	}
	if a.f.whileJudged != nil {
		defer a.f.whileJudged()()
	}
	return a.Authority.Evaluate(req)
}

func (a askingRules) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	a.f.asked++
	if a.f.duringAsk != nil {
		a.f.duringAsk()
	}
	return toolperm.Decision{Allowed: true, Choice: toolperm.ChoiceOnce}, nil
}

func newDecidedFixture(t testing.TB) *decidedFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	f := &decidedFixture{t: t, project: filepath.Join(base, "project"), added: filepath.Join(base, "added"), outside: filepath.Join(base, "outside")}
	for folder, body := range map[string]string{f.at("a"): "decided inside", f.at("other"): otherBody, f.added: otherBody, f.outside: otherBody} {
		writeFixtureFile(t, filepath.Join(folder, "x.txt"), body)
		writeFixtureFile(t, filepath.Join(folder, "d", "y.txt"), body)
	}
	writeFixtureFile(t, f.at("from/s.txt"), "source inside")
	f.rule("fs.read", f.added, seam.PermissionAlwaysAllow)
	authority, err := toolperm.New(toolperm.Deps{Questions: askuser.New(), Config: noConfig{},
		Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: f.rules}, 1 }})
	if err != nil {
		t.Fatal(err)
	}
	policy := tools.TierPolicy{SecurityRules: func() []seam.PermissionRule { return f.rules }, DataRoot: filepath.Join(base, "data")}
	f.registry = tools.NewRegistry(policy)
	f.authority = askingRules{authority, f}
	f.registry.SetPermissions(f.authority, nil)
	f.registry.RegisterRich(fstools.FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if f.afterDecision != nil {
			f.afterDecision()
		}
		if f.decideOnly {
			return tools.TextResult("decided"), nil
		}
		if f.approve != nil {
			ctx = tools.WithExactApproval(ctx, f.approve)
		}
		return fstools.Dispatch(workspace.WithDefaultRoot(ctx, workspace.Root{Path: f.project, Source: "test"}), policy, call.Arguments)
	})
	return f
}

func (f *decidedFixture) at(path string) string {
	return filepath.Join(f.project, filepath.FromSlash(path))
}

func (f *decidedFixture) rule(subject, folder string, level seam.PermissionLevel) {
	f.rules = append(f.rules, seam.PermissionRule{Subject: subject, Agent: "*", Scope: "path:" + folder, Level: level})
}

func (f *decidedFixture) call(name string, args map[string]any) tools.ToolResult {
	f.t.Helper()
	tier := f.tier
	if tier == "" {
		tier = seam.PermissionTierProject
	}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op", WorkspaceRoot: f.project,
		AcceptedOrigin: &seam.AcceptedOrigin{}, StandingAgentID: f.agent,
		OperatorGrant: f.grant, CheckOperatorGrant: func(context.Context, *seam.OperatorGrantSnapshot) error { return nil },
		EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
			return func(context.Context) error { return nil }, nil
		},
		PermissionTier: seam.ResolvedPermissionTier{Tier: tier, Source: seam.PermissionTierSourceConversation}})
	raw, _ := json.Marshal(args)
	result, err := f.registry.Run(ctx, tools.ToolCall{ID: "call", Name: name, Arguments: raw})
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func linkDir(t testing.TB, target, path string) {
	t.Helper()
	if err := makeLink(target, path); err != nil {
		t.Fatal(err)
	}
}

func makeLink(target, path string) error {
	if runtime.GOOS != "windows" {
		return os.Symlink(target, path)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
		return fmt.Errorf("mklink /J: %w: %s", err, out)
	}
	return nil
}

// swap puts the folder a aside and has its name lead to target.
func (f *decidedFixture) swap(target string) func() {
	return func() {
		f.t.Helper()
		if err := os.Rename(f.at("a"), f.at("a-aside")); err != nil {
			f.t.Fatal(err)
		}
		linkDir(f.t, target, f.at("a"))
	}
}

// saveOver replaces a file as many editors save: a new file renamed over it.
func (f *decidedFixture) saveOver(path, body string) func() {
	return func() {
		f.t.Helper()
		writeFixtureFile(f.t, f.at(path)+".tmp", body)
		if err := os.Rename(f.at(path)+".tmp", f.at(path)); err != nil {
			f.t.Fatal(err)
		}
	}
}

func contentsOf(t testing.TB, folders ...string) string {
	t.Helper()
	var all strings.Builder
	for _, folder := range folders {
		err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			all.WriteString(path + "\n")
			if entry.Type().IsRegular() {
				body, err := os.ReadFile(path)
				all.Write(body)
				return err
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return all.String()
}

type decidedAction struct {
	name string
	args map[string]any
	// after is a file and what it holds once the action worked on a's file.
	after, body string
}

func decidedActions() []decidedAction {
	edits := []any{map[string]any{"search": "inside", "replace": "edited"}}
	return []decidedAction{
		{"read", map[string]any{"action": "read", "path": "a/x.txt"}, "", ""},
		{"write", map[string]any{"action": "write", "path": "a/x.txt", "content": "new"}, "a/x.txt", "new"},
		{"append", map[string]any{"action": "write", "path": "a/x.txt", "content": "+", "append": true}, "a/x.txt", "saved inside+"},
		{"create", map[string]any{"action": "write", "path": "a/new.txt", "content": "new"}, "a/new.txt", "new"},
		{"create only", map[string]any{"action": "write", "path": "a/new.txt", "content": "new", "overwrite": false}, "a/new.txt", "new"},
		{"create in missing folder", map[string]any{"action": "write", "path": "a/p/q/new.txt", "content": "new"}, "a/p/q/new.txt", "new"},
		{"edit", map[string]any{"action": "edit", "path": "a/x.txt", "edits": edits}, "a/x.txt", "saved edited"},
		{"list", map[string]any{"action": "list", "directory": "a", "pattern": "*.txt"}, "", ""},
		{"list below", map[string]any{"action": "list", "directory": "a", "pattern": "d/*.txt"}, "", ""},
		{"search", map[string]any{"action": "search", "directory": "a", "pattern": "inside"}, "", ""},
		{"search a file", map[string]any{"action": "search", "directory": "a/x.txt", "pattern": "inside"}, "", ""},
		{"delete", map[string]any{"action": "delete", "path": "a/x.txt"}, "a/x.txt", ""},
		{"delete folder", map[string]any{"action": "delete", "path": "a/d", "recursive": true}, "a/d/y.txt", ""},
		{"move from", map[string]any{"action": "move", "source": "a/x.txt", "destination": "from/n.txt"}, "from/n.txt", "saved inside"},
		{"move to", map[string]any{"action": "move", "source": "from/s.txt", "destination": "a/new.txt"}, "a/new.txt", "source inside"},
		{"move over", map[string]any{"action": "move", "source": "from/s.txt", "destination": "a/x.txt", "overwrite": true}, "a/x.txt", "source inside"},
		{"copy from", map[string]any{"action": "move", "source": "a/x.txt", "destination": "from/n.txt", "copy": true}, "from/n.txt", "saved inside"},
		{"copy to", map[string]any{"action": "move", "source": "from/s.txt", "destination": "a/new.txt", "copy": true}, "a/new.txt", "source inside"},
		{"copy over", map[string]any{"action": "move", "source": "from/s.txt", "destination": "a/x.txt", "copy": true, "overwrite": true}, "a/x.txt", "source inside"},
	}
}

// execProbe is the check exec makes right before it starts a command.
func execProbe(f *decidedFixture, refused *error) tools.RichHandler {
	return func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
		if f.afterDecision != nil {
			f.afterDecision()
		}
		*refused = tools.CheckExecutionOperatorGrant(ctx)
		return tools.TextResult("probed"), nil
	}
}
