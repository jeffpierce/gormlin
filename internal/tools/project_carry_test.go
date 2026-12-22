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

// homeProject is a project below a scratch home folder, with two credential
// locations that were moved into it by configuration.
func homeProject(t *testing.T) (project string, call func(args map[string]any) tools.ToolResult) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	home = filepath.Join(home, "project")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", filepath.Join(home, ".config", "gh"))
	t.Setenv("CODEX_HOME", "")
	policy := tools.TierPolicy{DataRoot: filepath.Join(t.TempDir(), "data"), ClaudeCredentialsPath: filepath.Join(home, "a long outer folder", "deep", "codex", "auth.json")}
	registry := tools.NewRegistry(policy)
	registry.RegisterRich(fs.FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		return fs.Dispatch(workspace.WithDefaultRoot(ctx, workspace.Root{Path: home, Source: "test"}), policy, call.Arguments)
	})
	return home, func(args map[string]any) tools.ToolResult {
		t.Helper()
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "carry", WorkspaceRoot: home,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation}})
		raw, _ := json.Marshal(args)
		result, err := registry.Run(ctx, tools.ToolCall{ID: "carry", Name: "fs", Arguments: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
}

func folderLink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v: %s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestProjectMoveNeverCarriesACredentialLocation(t *testing.T) {
	outer := "a long outer folder"
	linked := func(t *testing.T, home string) {
		if err := os.Rename(filepath.Join(home, ".config"), filepath.Join(home, "dots")); err != nil {
			t.Fatal(err)
		}
		folderLink(t, filepath.Join(home, "dots"), filepath.Join(home, ".config"))
	}
	for name, c := range map[string]struct {
		prepare func(t *testing.T, home string)
		args    map[string]any
	}{
		"the folder above it":            {nil, map[string]any{"action": "move", "source": ".config", "destination": "moved"}},
		"two folders above it":           {nil, map[string]any{"action": "move", "source": outer, "destination": "moved"}},
		"overwriting":                    {nil, map[string]any{"action": "move", "source": ".config", "destination": "moved", "overwrite": true}},
		"the location itself":            {nil, map[string]any{"action": "move", "source": ".config/gh", "destination": "moved"}},
		"a folder inside it":             {nil, map[string]any{"action": "move", "source": ".config/gh/more", "destination": "moved"}},
		"a copy of the folder above it":  {nil, map[string]any{"action": "move", "source": ".config", "destination": "moved", "copy": true}},
		"a link on the way to it":        {linked, map[string]any{"action": "move", "source": ".config", "destination": "moved"}},
		"the folder that link leads to":  {linked, map[string]any{"action": "move", "source": "dots", "destination": "moved"}},
		"a file over a link to it":       {linked, map[string]any{"action": "move", "source": "plain.txt", "destination": ".config", "overwrite": true}},
		"deleting a link on the way":     {linked, map[string]any{"action": "delete", "path": ".config", "recursive": true}},
		"the folder by its short name":   {shortName, map[string]any{"action": "move", "source": "ALONGO~1", "destination": "moved"}},
		"the folder in another spelling": {otherCase, map[string]any{"action": "move", "source": ".CONFIG", "destination": "moved"}},
	} {
		t.Run(name, func(t *testing.T) {
			home, call := homeProject(t)
			writeFixtureFile(t, filepath.Join(home, ".config", "gh", "hosts.yml"), keyMaterial)
			writeFixtureFile(t, filepath.Join(home, ".config", "gh", "more", "x"), keyMaterial)
			writeFixtureFile(t, filepath.Join(home, outer, "deep", "codex", "auth.json"), keyMaterial)
			writeFixtureFile(t, filepath.Join(home, "plain.txt"), "plain")
			if c.prepare != nil {
				c.prepare(t, home)
			}
			result := call(c.args)
			if !result.IsError {
				t.Fatalf("allowed: %s", result.Content)
			}
			for _, path := range []string{filepath.Join(home, ".config", "gh", "hosts.yml"), filepath.Join(home, outer, "deep", "codex", "auth.json")} {
				if data, err := os.ReadFile(path); err != nil || string(data) != keyMaterial {
					t.Fatalf("%s: %q %v", path, data, err)
				}
			}
			if _, err := os.Lstat(filepath.Join(home, "moved")); !os.IsNotExist(err) {
				t.Fatalf("the destination exists: %v", err)
			}
			if !strings.Contains(result.Content, tools.ReadRuleCredential) && c.args["copy"] == nil {
				t.Fatalf("no typed cause: %+v %s", result.Failure, result.Content)
			}
			t.Log(result.Content)
		})
	}
}

func shortName(t *testing.T, home string) {
	if _, err := os.Stat(filepath.Join(home, "ALONGO~1")); err != nil {
		t.Skip("this volume makes no short names")
	}
}

func otherCase(t *testing.T, home string) {
	if _, err := os.Stat(filepath.Join(home, ".CONFIG")); err != nil {
		t.Skip("this volume tells upper from lower case")
	}
}

// Folders with nothing to protect still move, and a hard link to a credential
// file is refused by what it is, wherever its folder goes.
func TestProjectMovesOtherFolders(t *testing.T) {
	home, call := homeProject(t)
	writeFixtureFile(t, filepath.Join(home, ".config", "gh", "hosts.yml"), keyMaterial)
	writeFixtureFile(t, filepath.Join(home, "bag", "note.txt"), "ordinary note")
	hardLink(t, filepath.Join(home, ".config", "gh", "hosts.yml"), filepath.Join(home, "bag", "linked.txt"))
	if result := call(map[string]any{"action": "move", "source": "bag", "destination": "sack"}); result.IsError {
		t.Fatalf("%s", result.Content)
	}
	if result := call(map[string]any{"action": "read", "path": "sack/note.txt"}); result.IsError || !strings.Contains(result.Content, "ordinary note") {
		t.Fatalf("%s", result.Content)
	}
	if result := call(map[string]any{"action": "read", "path": "sack/linked.txt"}); !result.IsError || strings.Contains(result.Content, keyMaterial) {
		t.Fatalf("read through the moved hard link: %s", result.Content)
	}
	folderLink(t, filepath.Join(home, "sack"), filepath.Join(home, "way"))
	if result := call(map[string]any{"action": "move", "source": "way", "destination": "road"}); result.IsError {
		t.Fatalf("%s", result.Content)
	}
	if result := call(map[string]any{"action": "delete", "path": "road", "recursive": true}); result.IsError {
		t.Fatalf("%s", result.Content)
	}
	if _, err := os.Stat(filepath.Join(home, "sack", "note.txt")); err != nil {
		t.Fatal(err)
	}
}
