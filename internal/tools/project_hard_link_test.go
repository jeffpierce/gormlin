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
)

const keyMaterial = "PRIVATE KEY MATERIAL"

// hardLink makes a second name for target; every file system the tests run on
// has hard links, so a failure is a failure.
func hardLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Link(target, link); err != nil {
		t.Fatal(err)
	}
}

// A hard link in the project to a credential file has an ordinary path; it is
// refused by the file's identity, for every action that returns or copies
// what is in it. An ordinary file with several names is still read.
func TestProjectReadsRefuseAHardLinkToACredentialFile(t *testing.T) {
	f := newReadBoundaryFixture(t)
	hardLink(t, filepath.Join(f.home, ".ssh", "id_test"), filepath.Join(f.project, "plain.txt"))
	writeFixtureFile(t, filepath.Join(f.home, ".ssh", "keys", "deep"), keyMaterial+"\n")
	hardLink(t, filepath.Join(f.home, ".ssh", "keys", "deep"), filepath.Join(f.project, "deep.txt"))
	hardLink(t, filepath.Join(f.project, "inside.txt"), filepath.Join(f.project, "second.txt"))
	hardLink(t, filepath.Join(f.project, "inside.txt"), filepath.Join(f.outside, "third.txt"))

	for name, args := range map[string]map[string]any{
		"read":      {"action": "read", "path": "plain.txt"},
		"nested":    {"action": "read", "path": "deep.txt"},
		"copy":      {"action": "move", "source": "plain.txt", "destination": "copied.txt", "copy": true},
		"edit":      {"action": "edit", "path": "plain.txt", "edits": []map[string]any{{"search": "PRIVATE", "replace": "PUBLIC"}}},
		"move":      {"action": "move", "source": "plain.txt", "destination": "copied.txt"},
		"append":    {"action": "write", "path": "plain.txt", "content": "ADDED", "append": true},
		"overwrite": {"action": "write", "path": "plain.txt", "content": "ADDED"},
	} {
		t.Run(name, func(t *testing.T) {
			result := f.run(t, seam.PermissionTierProject, args)
			requireReadRefused(t, result, "KEY MATERIAL", "is a hard link to a file inside one (SSH keys) ("+tools.ReadRuleCredential+", "+tools.ReadPathSSHKeys+")")
			if !strings.Contains(result.Content, ".txt") || !strings.Contains(result.Content, "only full access reads them") {
				t.Fatalf("the refusal does not name the path and what to do: %s", result.Content)
			}
			if result.Failure == nil || result.Failure.ReadPathClass != tools.ReadPathSSHKeys || result.Failure.ReadCause == "" {
				t.Fatalf("the refusal has no typed cause: %+v", result.Failure)
			}
			t.Log(result.Content)
		})
	}
	if _, err := os.Stat(filepath.Join(f.project, "copied.txt")); !os.IsNotExist(err) {
		t.Fatalf("the refused copy wrote its destination: %v", err)
	}
	for _, path := range []string{filepath.Join(f.project, "plain.txt"), filepath.Join(f.home, ".ssh", "id_test")} {
		if after, err := os.ReadFile(path); err != nil || string(after) != keyMaterial+"\n" {
			t.Fatalf("a refused change changed %s: %q %v", path, after, err)
		}
	}

	searched := f.run(t, seam.PermissionTierProject, map[string]any{"action": "search", "pattern": "KEY MATERIAL|secret-free"})
	if searched.IsError || strings.Contains(searched.Content, "KEY MATERIAL\"") || !strings.Contains(searched.Content, "second.txt") ||
		!strings.Contains(searched.Content, `"count":2`) || !strings.Contains(searched.Content, `"denied":2`) {
		t.Fatalf("search=%+v", searched)
	}
	requireReadServed(t, f.read(t, seam.PermissionTierProject, "second.txt"), "inside secret-free text")
	copied := f.run(t, seam.PermissionTierProject, map[string]any{"action": "move", "source": "second.txt", "destination": "fourth.txt", "copy": true})
	if copied.IsError {
		t.Fatalf("copy of an ordinary file with several names: %+v", copied)
	}
	requireReadServed(t, f.read(t, seam.PermissionTierFull, "plain.txt"), keyMaterial)
}

// Between the decision and the open, the folder holding the file is replaced
// with a link into a credential folder: copy, edit, move and append go through
// the boundary's own handles, so none follows it.
func TestProjectChangesRefuseAFolderSwappedAfterTheDecision(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"copy":   {"action": "move", "source": "sub/id_test", "destination": "copied.txt", "copy": true},
		"edit":   {"action": "edit", "path": "sub/id_test", "edits": []map[string]any{{"search": "PRIVATE", "replace": "PUBLIC"}}},
		"move":   {"action": "move", "source": "sub/id_test", "destination": "copied.txt"},
		"append": {"action": "write", "path": "sub/id_test", "content": "ADDED", "append": true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReadBoundaryFixture(t)
			sub, ssh := filepath.Join(f.project, "sub"), filepath.Join(f.home, ".ssh")
			writeFixtureFile(t, filepath.Join(sub, "id_test"), "PRIVATE but ordinary\n")
			swap := func(context.Context, string, bool) (func(context.Context) error, error) {
				if err := os.Rename(sub, sub+"-moved"); err != nil {
					return nil, err
				}
				if runtime.GOOS == "windows" {
					return nil, exec.Command("cmd", "/c", "mklink", "/J", sub, ssh).Run()
				}
				return nil, os.Symlink(ssh, sub)
			}
			ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation", WorkspaceRoot: f.project,
				PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation}, EnterTool: swap})
			raw, _ := json.Marshal(args)
			result, err := f.registry.Run(ctx, tools.ToolCall{ID: "call", Name: "fs", Arguments: raw})
			if err != nil {
				t.Fatal(err)
			}
			wants := tools.ReadRuleCredential
			if runtime.GOOS == "windows" && (name == "edit" || name == "append") {
				wants = "could not resolve " // neither follows a junction at all
			}
			requireReadRefused(t, result, keyMaterial, wants)
			if _, err := os.Stat(filepath.Join(f.project, "copied.txt")); !os.IsNotExist(err) {
				t.Fatalf("the credential was copied into the project: %v", err)
			}
			if key, err := os.ReadFile(filepath.Join(ssh, "id_test")); err != nil || string(key) != keyMaterial+"\n" {
				t.Fatalf("the credential was edited: %q %v", key, err)
			}
		})
	}
}
