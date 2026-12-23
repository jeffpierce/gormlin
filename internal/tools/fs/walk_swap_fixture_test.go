package fs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

const hiddenBody = "needle HIDDEN BYTES"

// swapFixture is a project at p where the operator denied fs on shut, and the
// registry every call goes through. decided runs once a call is decided and
// before the tool looks at anything.
type swapFixture struct {
	t         *testing.T
	p         string
	rules     []seam.PermissionRule
	registry  *tools.Registry
	decided   func()
	grant     *seam.OperatorGrantSnapshot // of a worker, see asWorker
	authority *toolperm.Authority
	enterTool func(context.Context, string, bool) (func(context.Context) error, error) // set where cards are answered
}

type noSwapConfig struct{ seam.ConfigControl }

func newSwapFixture(t *testing.T) *swapFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	s := &swapFixture{t: t, p: filepath.Join(base, "p")}
	for name, body := range map[string]string{
		"x/keep.txt": "needle keep", "x/d/open.txt": "needle open", "x/d/seen.txt": "needle seen", "x/d/.gitignore": "none",
		"shut/hidden.txt": hiddenBody, "shut/open.txt": hiddenBody, "shut/.gitignore": "seen.txt", "shut/d/hidden.txt": hiddenBody,
		"shut/way/pub/ok.txt": "needle ok", "shut/way/pub/more/ok2.txt": "needle ok2", "shut/other/pub/hidden.txt": hiddenBody,
	} {
		s.write(name, body)
	}
	s.rule("fs", "shut", seam.PermissionDeny)
	authority, err := toolperm.New(toolperm.Deps{Questions: askuser.New(), Config: noSwapConfig{},
		Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: s.rules}, 1 }})
	if err != nil {
		t.Fatal(err)
	}
	policy := tools.TierPolicy{SecurityRules: func() []seam.PermissionRule { return s.rules }, DataRoot: filepath.Join(base, "data")}
	s.registry, s.authority = tools.NewRegistry(policy), authority
	s.registry.SetPermissions(authority, nil)
	s.registry.RegisterRich(FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if decided := s.decided; decided != nil {
			s.decided = nil
			decided()
		}
		return Dispatch(workspace.WithDefaultRoot(ctx, workspace.Root{Path: s.p, Source: "test"}), policy, call.Arguments)
	})
	return s
}

// check panics: a swap runs in the tool's goroutine, where Fatal would leave the
// call waiting. The registry turns it into a failed call.
func (s *swapFixture) check(err error) {
	if err != nil {
		panic(err)
	}
}

func (s *swapFixture) at(name string) string { return filepath.Join(s.p, filepath.FromSlash(name)) }

func (s *swapFixture) write(name, body string) {
	s.check(errors.Join(os.MkdirAll(filepath.Dir(s.at(name)), 0o755), os.WriteFile(s.at(name), []byte(body), 0o600)))
}

func (s *swapFixture) rule(subject, name string, level seam.PermissionLevel) {
	s.rules = append(s.rules, seam.PermissionRule{Subject: subject, Agent: "*", Scope: "path:" + s.at(name), Level: level})
}

func (s *swapFixture) rename(from, to string) { s.check(os.Rename(s.at(from), s.at(to))) }

// link makes name lead to the folder target.
func (s *swapFixture) link(target, name string) {
	if runtime.GOOS != "windows" {
		s.check(os.Symlink(s.at(target), s.at(name)))
		return
	}
	s.check(exec.Command("cmd", "/c", "mklink", "/J", s.at(name), s.at(target)).Run())
}

func (s *swapFixture) linkFile(target, name string) { s.check(os.Symlink(s.at(target), s.at(name))) }

func (s *swapFixture) linkRelative(target, name string) {
	s.check(os.Symlink(filepath.FromSlash(target), s.at(name)))
}

// needFileLinks skips the test where the user may not make links to files.
func (s *swapFixture) needFileLinks() {
	s.t.Helper()
	if err := os.Symlink("nothing", s.at("probe")); err != nil {
		s.t.Skipf("no file symlinks here: %v", err)
	}
	s.check(os.Remove(s.at("probe")))
}

func (s *swapFixture) call(tier seam.PermissionTier, args map[string]any) tools.ToolResult {
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op", WorkspaceRoot: s.p,
		AcceptedOrigin: &seam.AcceptedOrigin{}, OperatorGrant: s.grant, CheckOperatorGrant: grantStands, EnterTool: s.enterTool,
		PermissionTier: seam.ResolvedPermissionTier{Tier: tier, Source: seam.PermissionTierSourceConversation}})
	raw, _ := json.Marshal(args)
	result, err := s.registry.Run(ctx, tools.ToolCall{ID: "call", Name: "fs", Arguments: raw})
	s.check(err)
	return result
}

// move is a real fs.move by an agent at Full.
func (s *swapFixture) move(from, to string) {
	if result := s.call(seam.PermissionTierFull, map[string]any{"action": "move", "source": from, "destination": to}); result.IsError {
		panic(result.Content)
	}
}

// onJudged runs swap once, when the walk has judged name and not opened it.
func (s *swapFixture) onJudged(name string, swap func()) {
	testHookJudged = func(path string) {
		if path == s.at(name) {
			testHookJudged = nil
			swap()
		}
	}
	s.t.Cleanup(func() { testHookJudged = nil })
}
