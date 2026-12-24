package toolperm_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The person closes a folder through a link and points the link at another
// folder; then an agent takes the link away. Both folders stay closed, also
// after a restart: the link goes only when the second one is saved.
func TestDenyFollowsALinkThatWasPointedElsewhere(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	first, second, link := filepath.Join(base, "first"), filepath.Join(base, "second"), filepath.Join(base, "link")
	must(os.Mkdir(first, 0o700))
	must(os.Mkdir(second, 0o700))
	point := func(target string) {
		t.Helper()
		if runtime.GOOS == "windows" {
			must(exec.Command("cmd", "/c", "mklink", "/J", link, target).Run())
			return
		}
		must(os.Symlink(target, link))
	}
	remove := func(perms *toolperm.Authority, path string) tools.ToolResult {
		t.Helper()
		registry := tools.NewRegistry(tools.AllowAllLocal{})
		registry.SetPermissions(perms, nil)
		registry.Register(tools.ToolDefinition{Name: "fs", Description: "x", InputSchema: []byte(`{"type":"object"}`)},
			func(context.Context, tools.ToolCall) (string, error) { return "removed", os.Remove(path) })
		arguments, _ := json.Marshal(map[string]any{"action": "delete", "path": path})
		result, err := registry.Run(context.Background(), tools.ToolCall{ID: "call-1", Name: "fs", Arguments: arguments})
		must(err)
		return result
	}
	ctx, log, root := context.Background(), slog.New(slog.DiscardHandler), t.TempDir()
	open := func() (*config.Authority, *toolperm.Authority, func()) {
		t.Helper()
		h, err := homes.Open(root, log)
		must(err)
		seed := config.Defaults().WithDataRoot(root)
		seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
		saved, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
		must(err)
		perms, err := toolperm.New(toolperm.Deps{Security: saved.Security, FollowRuleLinks: saved.FollowRuleLinks, Questions: askuser.New(), Config: saved})
		must(err)
		return saved, perms, func() { saved.Close(); must(h.Close()) }
	}
	decide := func(perms *toolperm.Authority, action, path string) toolperm.Outcome {
		return perms.Evaluate(toolperm.Request{Subjects: toolperm.SubjectChain("fs", action, "", ""), Agent: "sandy", Scopes: []string{"path:" + path}}).Outcome
	}

	saved, perms, shut := open()
	point(first)
	receipt, err := saved.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin", Patch: seam.ConfigPatch{
		Security: &seam.SecurityConfig{Permissions: []seam.PermissionRule{{Subject: "fs.read", Agent: "*", Scope: "path:" + link, Level: seam.PermissionDeny}}}}})
	must(err)
	if receipt.Outcome != "applied" {
		t.Fatalf("%+v", receipt)
	}
	must(os.Remove(link))
	point(second)

	// While the settings cannot be written, only the link has to stay.
	other, settings := filepath.Join(base, "other.txt"), filepath.Join(root, settingsfile.Path)
	must(os.WriteFile(other, nil, 0o600))
	must(os.Rename(settings, settings+".aside"))
	must(os.Mkdir(settings, 0o700))
	if got := remove(perms, other); got.IsError {
		t.Fatalf("deleting another file: %s", got.Content)
	}
	if got := remove(perms, link); !got.IsError || got.Failure == nil || got.Failure.Cause.Type != toolperm.SourceFolderUnsaved {
		t.Fatalf("deleting the link before its folder is saved: %+v", got)
	}
	must(os.Remove(settings))
	must(os.Rename(settings+".aside", settings))
	if got := remove(perms, link); got.IsError {
		t.Fatalf("deleting the link: %s", got.Content)
	}
	for _, when := range []string{"link gone", "restarted"} {
		for _, folder := range []string{first, second} {
			if got := decide(perms, "read", filepath.Join(folder, "x.txt")); got != toolperm.Deny {
				t.Errorf("%s, reading in %s: %s", when, filepath.Base(folder), got)
			}
		}
		shut()
		_, perms, shut = open()
	}
	shut()
}
