package tools_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A search or list of a folder the operator added checks every entry before
// it descends or reads: a credential folder inside it is never entered.
func TestProjectWalkNeverEntersACredentialFolderInsideAnAddedFolder(t *testing.T) {
	f := newReadBoundaryFixture(t)
	f.rules = []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "path:" + f.home, Level: seam.PermissionAlwaysAllow}}
	searched := f.run(t, seam.PermissionTierProject, map[string]any{"action": "search", "pattern": "MATERIAL|added folder", "directory": f.home})
	if searched.IsError || strings.Contains(searched.Content, "PRIVATE KEY MATERIAL") || !strings.Contains(searched.Content, "added folder text") ||
		!strings.Contains(searched.Content, "project mode did not read them") {
		t.Fatalf("search of the added folder=%+v", searched)
	}
	listed := f.run(t, seam.PermissionTierProject, map[string]any{"action": "list", "pattern": "**/*", "directory": f.home, "include_ignored": true})
	if listed.IsError || strings.Contains(listed.Content, "id_test") || !strings.Contains(listed.Content, "added.txt") ||
		!strings.Contains(listed.Content, "project mode did not read them") {
		t.Fatalf("list of the added folder=%+v", listed)
	}
}

// A .gitignore is read too: one that is a link out is not read, so its rules
// do not decide what the search sees.
func TestProjectSearchDoesNotReadAGitignoreThatLeadsOutside(t *testing.T) {
	f := newReadBoundaryFixture(t)
	writeFixtureFile(t, filepath.Join(f.outside, "rules"), "inside.txt\n")
	symlinkOrSkip(t, filepath.Join(f.outside, "rules"), filepath.Join(f.project, ".gitignore"))
	searched := f.run(t, seam.PermissionTierProject, map[string]any{"action": "search", "pattern": "secret-free"})
	if searched.IsError || !strings.Contains(searched.Content, "inside secret-free text") {
		t.Fatalf("a .gitignore outside the boundary decided the search: %+v", searched)
	}
}

// A list reads each match's metadata; a link that leads out is not followed
// for it.
func TestProjectListDoesNotReadMetadataThroughALinkOutside(t *testing.T) {
	f := newReadBoundaryFixture(t)
	symlinkOrSkip(t, filepath.Join(f.outside, "outside.txt"), filepath.Join(f.project, "link.txt"))
	listed := f.run(t, seam.PermissionTierProject, map[string]any{"action": "list", "pattern": "*.txt"})
	if listed.IsError || strings.Contains(listed.Content, `link.txt","size"`) || !strings.Contains(listed.Content, "inside.txt") ||
		!strings.Contains(listed.Content, `"denied":1`) || !strings.Contains(listed.Content, "project mode did not read them") {
		t.Fatalf("list=%+v", listed)
	}
}

// Gormlin's own model and Microsoft 365 sign-ins, and Google's Windows
// credentials, are credential locations: refused even inside an added folder.
func TestProjectReadRefusesGormlinsOtherSignIns(t *testing.T) {
	f := newReadBoundaryFixture(t)
	base := filepath.Dir(f.project)
	t.Setenv("CODEX_HOME", filepath.Join(base, "codex-env"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(base, "claude-env"))
	t.Setenv("APPDATA", filepath.Join(base, "appdata"))
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "localappdata"))
	f.rules = []seam.PermissionRule{{Subject: "fs.read", Agent: "*", Scope: "path:" + base, Level: seam.PermissionAlwaysAllow}}
	for _, path := range []string{
		filepath.Join(f.home, ".codex", "auth.json"),
		filepath.Join(base, "codex-env", "auth.json"),
		filepath.Join(f.home, ".claude", ".credentials.json"),
		filepath.Join(base, "claude-env", ".credentials.json"),
		filepath.Join(base, "data-mcp", "ms365", "auth", ".token-cache.json"),
		filepath.Join(base, "appdata", "gcloud", "application_default_credentials.json"),
	} {
		writeFixtureFile(t, path, "SIGN-IN TOKEN\n")
		requireReadRefused(t, f.read(t, seam.PermissionTierProject, path), "SIGN-IN TOKEN", "is inside one")
	}
	requireReadServed(t, f.read(t, seam.PermissionTierProject, filepath.Join(f.home, "notes", "added.txt")), "added folder text")
}

// A browser page cannot raise the operator's Ask, so a file page opens only
// from a folder the operator set to Always allow for file reads.
func TestProjectBrowserFileURLOpensOnlyAlwaysAllowFolders(t *testing.T) {
	f := newReadBoundaryFixture(t)
	navigate := f.browserNavigator(t)
	page := fileURLOf(filepath.Join(f.home, "notes", "added.txt"))
	f.rules = []seam.PermissionRule{{Subject: "fs.read", Agent: "*", Scope: "path:" + f.home, Level: seam.PermissionAsk}}
	if result, opened := navigate(page); !result.IsError || opened {
		t.Fatalf("an Ask first folder opened in the browser: %+v", result)
	}
	f.rules[0].Level = seam.PermissionAlwaysAllow
	if result, opened := navigate(page); result.IsError || !opened {
		t.Fatalf("an Always allow folder did not open: %+v", result)
	}
}
