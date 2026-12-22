package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/fs"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// readBoundaryFixture is a project folder, a folder beside it, and a home
// folder that holds an SSH key. HOME (USERPROFILE on Windows) points at the
// fixture's home, so the credential list resolves inside the test.
type readBoundaryFixture struct {
	project, outside, home string
	rules                  []seam.PermissionRule
	registry               *tools.Registry
}

func newReadBoundaryFixture(t *testing.T) *readBoundaryFixture {
	t.Helper()
	base := t.TempDir()
	f := &readBoundaryFixture{project: filepath.Join(base, "project"), outside: filepath.Join(base, "outside"), home: filepath.Join(base, "home")}
	t.Setenv("HOME", f.home)
	t.Setenv("USERPROFILE", f.home)
	writeFixtureFile(t, filepath.Join(f.project, "inside.txt"), "inside secret-free text\n")
	writeFixtureFile(t, filepath.Join(f.outside, "outside.txt"), "outside-only text\n")
	writeFixtureFile(t, filepath.Join(f.home, "notes", "added.txt"), "added folder text\n")
	writeFixtureFile(t, filepath.Join(f.home, ".ssh", "id_test"), "PRIVATE KEY MATERIAL\n")
	policy := tools.TierPolicy{SecurityRules: func() []seam.PermissionRule { return f.rules }, DataRoot: filepath.Join(base, "data")}
	return f.withPolicy(f.project, policy)
}

// withPolicy points the fixture at another project folder and policy.
func (f *readBoundaryFixture) withPolicy(project string, policy tools.TierPolicy) *readBoundaryFixture {
	f.project, f.registry = project, tools.NewRegistry(policy)
	f.registry.RegisterRich(fs.FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		ctx = workspace.WithDefaultRoot(ctx, workspace.Root{Path: project, Source: "test"})
		return fs.Dispatch(ctx, policy, call.Arguments)
	})
	return f
}

func writeFixtureFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *readBoundaryFixture) run(t *testing.T, tier seam.PermissionTier, args map[string]any) tools.ToolResult {
	t.Helper()
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "operation", ConfigRevision: seam.ConfigRevisionInt(3), WorkspaceRoot: f.project,
		PermissionTier: seam.ResolvedPermissionTier{Tier: tier, Source: seam.PermissionTierSourceConversation, ConfigRevision: seam.ConfigRevisionInt(3)},
	})
	raw, _ := json.Marshal(args)
	result, err := f.registry.Run(ctx, tools.ToolCall{ID: "call", Name: "fs", Arguments: raw})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func (f *readBoundaryFixture) read(t *testing.T, tier seam.PermissionTier, path string) tools.ToolResult {
	t.Helper()
	return f.run(t, tier, map[string]any{"action": "read", "path": path})
}

func requireReadRefused(t *testing.T, result tools.ToolResult, leaked, wants string) {
	t.Helper()
	if !result.IsError || strings.Contains(result.Content, leaked) || !strings.Contains(result.Content, wants) {
		t.Fatalf("read was not refused with %q: %+v", wants, result)
	}
}

func requireReadServed(t *testing.T, result tools.ToolResult, content string) {
	t.Helper()
	if result.IsError || !strings.Contains(result.Content, content) {
		t.Fatalf("read was not served (want %q): %+v", content, result)
	}
}

// symlinkOrSkip makes a symlink, skipping where the account may not create
// one (Windows without Developer Mode); junctions cover Windows separately.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks need Developer Mode or admin here: %v", err)
		}
		t.Fatal(err)
	}
}

func TestProjectReadNormalReadInsideIsServed(t *testing.T) {
	f := newReadBoundaryFixture(t)
	requireReadServed(t, f.read(t, seam.PermissionTierProject, "inside.txt"), "inside secret-free text")
	requireReadServed(t, f.read(t, seam.PermissionTierProject, filepath.Join(f.project, "inside.txt")), "inside secret-free text")
}

func TestProjectReadRefusesAbsolutePathOutside(t *testing.T) {
	f := newReadBoundaryFixture(t)
	outside := filepath.Join(f.outside, "outside.txt")
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, outside), "outside-only text", "is outside them")
	// Full is untouched, and Plan is left alone until it is ruled on.
	requireReadServed(t, f.read(t, seam.PermissionTierFull, outside), "outside-only text")
	requireReadServed(t, f.read(t, seam.PermissionTierPlan, outside), "outside-only text")
}

func TestProjectReadRefusesDotDotEscape(t *testing.T) {
	f := newReadBoundaryFixture(t)
	escape := filepath.Join("..", "outside", "outside.txt")
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, escape), "outside-only text", "is outside them")
}

func TestProjectReadRefusesSymlinkOut(t *testing.T) {
	f := newReadBoundaryFixture(t)
	symlinkOrSkip(t, filepath.Join(f.outside, "outside.txt"), filepath.Join(f.project, "link.txt"))
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, "link.txt"), "outside-only text", "is a link that leads outside them")
	symlinkOrSkip(t, f.outside, filepath.Join(f.project, "linkdir"))
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, filepath.Join("linkdir", "outside.txt")), "outside-only text", "is a link that leads outside them")
}

// A Windows junction is the link Windows users make without Developer Mode;
// the boundary resolves it like a symlink.
func TestProjectReadRefusesJunctionOut(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions are a Windows file system feature")
	}
	f := newReadBoundaryFixture(t)
	junction := filepath.Join(f.project, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, f.outside).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, filepath.Join("junction", "outside.txt")), "outside-only text", "is a link that leads outside them")
	listed := f.run(t, seam.PermissionTierProject, map[string]any{"action": "list", "pattern": "**/*.txt", "directory": "junction"})
	requireReadRefused(t, listed, "outside.txt", "is a link that leads outside them")
}

func TestProjectReadAddedFolderServesButNeverItsCredentials(t *testing.T) {
	f := newReadBoundaryFixture(t)
	added := filepath.Join(f.home, "notes", "added.txt")
	key := filepath.Join(f.home, ".ssh", "id_test")
	// Before the operator adds the folder, it is outside.
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, added), "added folder text", "is outside them")
	f.rules = []seam.PermissionRule{{Subject: "fs.read", Agent: "*", Scope: "path:" + f.home, Level: seam.PermissionAlwaysAllow}}
	requireReadServed(t, f.read(t, seam.PermissionTierProject, added), "added folder text")
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, key), "PRIVATE KEY MATERIAL", "is inside one (SSH keys)")
	// A link to the key from inside the project is refused as a credential too.
	symlinkOrSkip(t, key, filepath.Join(f.project, "key-link"))
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, "key-link"), "PRIVATE KEY MATERIAL", "is inside one (SSH keys)")
}

func TestProjectReadDenyRuleAddsNoFolder(t *testing.T) {
	f := newReadBoundaryFixture(t)
	f.rules = []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "path:" + f.outside, Level: seam.PermissionDeny}}
	requireReadRefused(t, f.read(t, seam.PermissionTierProject, filepath.Join(f.outside, "outside.txt")), "outside-only text", "is outside them")
}

func TestProjectSearchSkipsLinksOutside(t *testing.T) {
	f := newReadBoundaryFixture(t)
	symlinkOrSkip(t, filepath.Join(f.outside, "outside.txt"), filepath.Join(f.project, "link.txt"))
	result := f.run(t, seam.PermissionTierProject, map[string]any{"action": "search", "pattern": "text"})
	if result.IsError || strings.Contains(result.Content, "outside-only text") || !strings.Contains(result.Content, "inside secret-free text") ||
		!strings.Contains(result.Content, `"denied":1`) || !strings.Contains(result.Content, "project mode did not read them") {
		t.Fatalf("search result=%+v", result)
	}
	outsideSearch := f.run(t, seam.PermissionTierProject, map[string]any{"action": "search", "pattern": "text", "directory": f.outside})
	requireReadRefused(t, outsideSearch, "outside-only text", "is outside them")
}

func TestProjectListRefusesAPatternThatWalksOutside(t *testing.T) {
	f := newReadBoundaryFixture(t)
	absolute := filepath.ToSlash(filepath.Join(f.outside, "*.txt"))
	requireReadRefused(t, f.run(t, seam.PermissionTierProject, map[string]any{"action": "list", "pattern": absolute}), "outside.txt", "is outside them")
	escape := f.run(t, seam.PermissionTierProject, map[string]any{"action": "list", "pattern": "../outside/*.txt"})
	requireReadRefused(t, escape, "outside.txt", "is outside them")
	inside := f.run(t, seam.PermissionTierProject, map[string]any{"action": "list", "pattern": "*.txt"})
	requireReadServed(t, inside, "inside.txt")
}

func TestProjectBrowserFileURLFollowsTheReadBoundary(t *testing.T) {
	f := newReadBoundaryFixture(t)
	opened := 0
	f.registry.RegisterRich(tools.ToolDefinition{Name: "browser",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["navigate"]},"url":{"type":"string"}}}`)},
		func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			opened++
			return tools.TextResult("opened"), nil
		})
	navigate := func(target string) tools.ToolResult {
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation", WorkspaceRoot: f.project,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation}})
		raw, _ := json.Marshal(map[string]any{"action": "navigate", "url": target})
		result, err := f.registry.Run(ctx, tools.ToolCall{ID: "nav", Name: "browser", Arguments: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	fileURL := func(path string) string {
		slashed := filepath.ToSlash(path)
		if !strings.HasPrefix(slashed, "/") {
			slashed = "/" + slashed
		}
		return "file://" + slashed
	}
	for _, target := range []string{fileURL(filepath.Join(f.outside, "outside.txt")), "view-source:" + fileURL(filepath.Join(f.home, ".ssh", "id_test"))} {
		if result := navigate(target); !result.IsError || !strings.Contains(result.Content, "project mode reads") {
			t.Fatalf("navigate %s result=%+v", target, result)
		}
	}
	if opened != 0 {
		t.Fatalf("a refused file URL reached the browser %d times", opened)
	}
	if result := navigate(fileURL(filepath.Join(f.project, "inside.txt"))); result.IsError || opened != 1 {
		t.Fatalf("inside file URL result=%+v opened=%d", result, opened)
	}
	if result := navigate("https://example.com/"); result.IsError || opened != 2 {
		t.Fatalf("web URL result=%+v opened=%d", result, opened)
	}
}

// browserNavigator registers a stand-in browser tool and returns a navigate
// call through the registry, reporting whether the call reached the tool.
func (f *readBoundaryFixture) browserNavigator(t *testing.T) func(string) (tools.ToolResult, bool) {
	t.Helper()
	opened := 0
	f.registry.RegisterRich(tools.ToolDefinition{Name: "browser",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["navigate"]},"url":{"type":"string"}}}`)},
		func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			opened++
			return tools.TextResult("opened"), nil
		})
	return func(target string) (tools.ToolResult, bool) {
		before := opened
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation", WorkspaceRoot: f.project,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation}})
		raw, _ := json.Marshal(map[string]any{"action": "navigate", "url": target})
		result, err := f.registry.Run(ctx, tools.ToolCall{ID: "nav", Name: "browser", Arguments: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result, opened > before
	}
}

func fileURLOf(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return "file://" + slashed
}

// The credential list is matched without regard to case, so ~/.SSH on a
// case-insensitive macOS or Windows volume is still the SSH folder.
func TestReadBoundaryCredentialMatchIgnoresCase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	boundary := tools.NewReadBoundary([]string{home}, nil, tools.CredentialSources{})
	for _, path := range []string{filepath.Join(home, ".SSH", "id_rsa"), filepath.Join(home, ".Gormlin", "settings.json"), filepath.Join(home, ".aws", "credentials")} {
		if verdict := boundary.Check(path); verdict.Allowed || verdict.Rule != tools.ReadRuleCredential {
			t.Fatalf("%s verdict=%+v", path, verdict)
		}
	}
	if verdict := boundary.Check(filepath.Join(home, "notes.txt")); !verdict.Allowed || verdict.PathClass != tools.ReadPathProject {
		t.Fatalf("plain file verdict=%+v", verdict)
	}
}

func TestReadBoundaryRefusesADanglingLink(t *testing.T) {
	project := t.TempDir()
	symlinkOrSkip(t, filepath.Join(project, "missing-target"), filepath.Join(project, "dangling"))
	verdict := tools.NewReadBoundary([]string{project}, nil, tools.CredentialSources{}).Check(filepath.Join(project, "dangling"))
	if verdict.Allowed || verdict.PathClass != tools.ReadPathUnresolvable {
		t.Fatalf("dangling link verdict=%+v", verdict)
	}
}
