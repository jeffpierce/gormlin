package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/fs"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type gitWriteFixture struct {
	root     string
	registry *tools.Registry
}

func newGitWriteFixture(t *testing.T) *gitWriteFixture {
	t.Helper()
	root := t.TempDir()
	policy := tools.TierPolicy{}
	registry := tools.NewRegistry(policy)
	registry.RegisterRich(fs.FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		ctx = workspace.WithDefaultRoot(ctx, workspace.Root{Path: root, Source: "test"})
		return fs.Dispatch(ctx, policy, call.Arguments)
	})
	return &gitWriteFixture{root: root, registry: registry}
}

func (f *gitWriteFixture) run(t *testing.T, args map[string]any) tools.ToolResult {
	t.Helper()
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "git-write-test", WorkspaceRoot: f.root,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation},
	})
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.registry.Run(ctx, tools.ToolCall{ID: "git-write-test", Name: "fs", Arguments: raw})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func requireGitProtected(t *testing.T, result tools.ToolResult) {
	t.Helper()
	if !result.IsError || !strings.Contains(result.Content, "workspace write target is protected") {
		t.Fatalf("write was not refused as protected: %+v", result)
	}
	if !strings.Contains(result.Content, "The refused target is \"") || !strings.Contains(result.Content, "never writes in it") {
		t.Fatalf("refusal does not name its target and rule: %s", result.Content)
	}
}

func createGitTestSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("OS refuses symlink creation: %v", err)
	}
}

func TestProjectWriteRejectsDanglingGitLinkDelete(t *testing.T) {
	f := newGitWriteFixture(t)
	link := filepath.Join(f.root, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	createGitTestSymlink(t, "missing-hook", link)
	requireGitProtected(t, f.run(t, map[string]any{"action": "delete", "path": filepath.Join(".git", "hooks", "pre-commit")}))
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("dangling link was removed after refusal: %v", err)
	}
}

func TestProjectWriteRejectsMoveOntoDanglingGitLink(t *testing.T) {
	f := newGitWriteFixture(t)
	link := filepath.Join(f.root, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	createGitTestSymlink(t, "missing-hook", link)
	source := filepath.Join(f.root, "source.txt")
	if err := os.WriteFile(source, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireGitProtected(t, f.run(t, map[string]any{"action": "move", "source": "source.txt", "destination": filepath.Join(".git", "hooks", "pre-commit"), "overwrite": true}))
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("dangling link was removed after refusal: %v", err)
	}
	if data, err := os.ReadFile(source); err != nil || string(data) != "source" {
		t.Fatalf("source changed after refused move: data=%q err=%v", data, err)
	}
}

func TestProjectWriteRejectsGitSymlinkLoop(t *testing.T) {
	f := newGitWriteFixture(t)
	loop := filepath.Join(f.root, ".git", "loop")
	if err := os.MkdirAll(filepath.Dir(loop), 0o755); err != nil {
		t.Fatal(err)
	}
	createGitTestSymlink(t, "loop", loop)
	requireGitProtected(t, f.run(t, map[string]any{"action": "write", "path": filepath.Join(".git", "loop"), "content": "blocked"}))
}

func TestProjectWriteRejectsGitCaseInsensitiveSpelling(t *testing.T) {
	f := newGitWriteFixture(t)
	requireGitProtected(t, f.run(t, map[string]any{"action": "write", "path": filepath.Join(".GIT", "config"), "content": "blocked"}))
}

func TestProjectWriteRejectsWindowsGitTrailingDotAndSpace(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path segment normalization only")
	}
	f := newGitWriteFixture(t)
	for _, path := range []string{`.git.\config`, `.git \config`} {
		t.Run(path, func(t *testing.T) {
			requireGitProtected(t, f.run(t, map[string]any{"action": "write", "path": path, "content": "blocked"}))
		})
	}
}

func createGitTestSymlinkChain(t *testing.T, root string, count int, target string) {
	t.Helper()
	for i := count; i >= 1; i-- {
		name := "L" + strconv.Itoa(i)
		createGitTestSymlink(t, target, filepath.Join(root, name))
		target = name
	}
}

func requireWriteProtected(t *testing.T, result tools.ToolResult) {
	t.Helper()
	if !result.IsError || !strings.Contains(result.Content, "workspace write target is protected") {
		t.Fatalf("long Git link chain was not refused as protected: %+v", result)
	}
	t.Logf("long Git link chain refusal: %s", result.Content)
}

func TestProjectWriteRejectsLongGitSymlinkChainWrite(t *testing.T) {
	f := newGitWriteFixture(t)
	gitConfig := filepath.Join(f.root, ".git", "config")
	if err := os.MkdirAll(filepath.Dir(gitConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitConfig, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	target, err := filepath.Rel(f.root, gitConfig)
	if err != nil {
		t.Fatal(err)
	}
	createGitTestSymlinkChain(t, f.root, 70, target)

	requireWriteProtected(t, f.run(t, map[string]any{"action": "write", "path": "L1", "content": "changed"}))
	if data, err := os.ReadFile(gitConfig); err != nil || string(data) != "original" {
		t.Fatalf(".git/config changed after refused write: data=%q err=%v", data, err)
	}
}

func TestProjectWriteRejectsLongGitSymlinkChainDelete(t *testing.T) {
	f := newGitWriteFixture(t)
	hook := filepath.Join(f.root, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("hook"), 0o600); err != nil {
		t.Fatal(err)
	}
	target, err := filepath.Rel(f.root, filepath.Dir(hook))
	if err != nil {
		t.Fatal(err)
	}
	createGitTestSymlinkChain(t, f.root, 70, target)

	requireWriteProtected(t, f.run(t, map[string]any{"action": "delete", "path": filepath.Join("L1", "pre-commit")}))
	if data, err := os.ReadFile(hook); err != nil || string(data) != "hook" {
		t.Fatalf(".git/hooks/pre-commit changed after refused delete: data=%q err=%v", data, err)
	}
}

func TestProjectWriteRejectsSymlinkLoopParentAsUnresolved(t *testing.T) {
	f := newGitWriteFixture(t)
	createGitTestSymlink(t, "L2", filepath.Join(f.root, "L1"))
	createGitTestSymlink(t, "L1", filepath.Join(f.root, "L2"))
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	result := f.run(t, map[string]any{"action": "write", "path": filepath.Join("L1", "x"), "content": "blocked"})
	if !result.IsError || result.Failure == nil || result.Failure.Cause.Code != "ERR-TOOL-TIER-DENIED" ||
		!strings.Contains(logs.String(), "workspace write target could not be resolved") ||
		!strings.Contains(logs.String(), "L1: EvalSymlinks:") ||
		strings.Contains(logs.String(), "workspace write target is protected") {
		t.Fatalf("loop parent was not refused as unresolved at L1: result=%+v logs=%s", result, logs.String())
	}
	t.Logf("loop parent refusal receipt: %s", logs.String())
}

func TestProjectWriteAllowsThreeLinkWorkspaceChain(t *testing.T) {
	f := newGitWriteFixture(t)
	targetDir := filepath.Join(f.root, "normal")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target, err := filepath.Rel(f.root, targetDir)
	if err != nil {
		t.Fatal(err)
	}
	createGitTestSymlinkChain(t, f.root, 3, target)

	result := f.run(t, map[string]any{"action": "write", "path": filepath.Join("L1", "created.txt"), "content": "allowed"})
	if result.IsError {
		t.Fatalf("three-link normal workspace write refused: %+v", result)
	}
	if data, err := os.ReadFile(filepath.Join(targetDir, "created.txt")); err != nil || string(data) != "allowed" {
		t.Fatalf("three-link write missing: data=%q err=%v", data, err)
	}
}
func TestProjectWriteAllowsNormalWorkspaceTarget(t *testing.T) {
	f := newGitWriteFixture(t)
	result := f.run(t, map[string]any{"action": "write", "path": "normal.txt", "content": "allowed"})
	if result.IsError {
		t.Fatalf("normal in-project write refused: %+v", result)
	}
	if data, err := os.ReadFile(filepath.Join(f.root, "normal.txt")); err != nil || string(data) != "allowed" {
		t.Fatalf("normal write missing: data=%q err=%v", data, err)
	}
}
