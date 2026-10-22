package providerhost

// The additive prerequisite-executable rows of credential-discovery.v1.md. The
// machine this runs on may or may not have node, npm or the Claude CLI, so these
// checks exercise the deterministic half: the row identities the frontend keys off,
// and the search's three outcomes — a resolved path, a completed search that found
// nothing (absent), and a search that could not run at all (not-checked with
// observation-unavailable, never an assumed absent).

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// The three row identities are a wire contract with the page: a source_id or kind
// that drifts silently turns a working state row into an unrecognised one.
func TestPrerequisiteRowIdentitiesAreFixed(t *testing.T) {
	want := []struct {
		sourceID string
		kind     seam.CredentialSourceKind
		label    string
	}{
		{"native:anthropic:node", seam.CredentialSourceKindNodeExecutable, "Node.js"},
		{"native:anthropic:npm", seam.CredentialSourceKindNpmExecutable, "npm"},
		{"native:anthropic:claude-cli", seam.CredentialSourceKindClaudeExecutable, "Claude Code CLI"},
	}
	got := prerequisiteExecutables()
	if len(got) != len(want) {
		t.Fatalf("prerequisite rows = %d, want %d", len(got), len(want))
	}
	for i, row := range got {
		if row.SourceID != want[i].sourceID || row.Kind != want[i].kind || row.Label != want[i].label {
			t.Errorf("row %d = %s/%s/%s, want %s/%s/%s", i, row.SourceID, row.Kind, row.Label,
				want[i].sourceID, want[i].kind, want[i].label)
		}
		if len(row.Names) == 0 {
			t.Errorf("row %s recognises no file names on %s", row.SourceID, runtime.GOOS)
		}
	}
}

// A search with no directories to walk did not observe anything, so it reports
// Completed false — which the row turns into not-checked, never absent.
func TestSearchWithNoDirectoriesIsNotCompleted(t *testing.T) {
	candidate := executableCandidate{SourceID: "native:anthropic:npm",
		Kind: seam.CredentialSourceKindNpmExecutable, Label: "npm", Names: npmExecutableNames()}
	if got := locateExecutable(quietLog(), "op-1", candidate, nil); got.Completed || got.Path != "" {
		t.Errorf("search over no directories = %+v, want an uncompleted empty search", got)
	}
	empty := executableCandidate{SourceID: "native:anthropic:npm", Kind: seam.CredentialSourceKindNpmExecutable}
	if got := locateExecutable(quietLog(), "op-1", empty, []string{t.TempDir()}); got.Completed {
		t.Errorf("search with no recognised names = %+v, want an uncompleted search", got)
	}
}

// A completed search reports the exact absolute path it resolved, and a completed
// search that resolved nothing reports absent rather than not-checked.
func TestSearchReportsTheResolvedPathOrACompletedMiss(t *testing.T) {
	directory := t.TempDir()
	candidate := executableCandidate{SourceID: "native:anthropic:npm",
		Kind: seam.CredentialSourceKindNpmExecutable, Label: "npm", Names: npmExecutableNames()}

	missed := locateExecutable(quietLog(), "op-1", candidate, []string{directory})
	if !missed.Completed || missed.Path != "" {
		t.Fatalf("empty directory search = %+v, want a completed search with no path", missed)
	}

	name := npmExecutableNames()[0]
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte("@echo off\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	found := locateExecutable(quietLog(), "op-1", candidate, []string{directory})
	if !found.Completed || found.Path != filepath.Clean(path) {
		t.Fatalf("search = %+v, want the resolved path %q", found, path)
	}
	if !filepath.IsAbs(found.Path) {
		t.Errorf("resolved path %q is not absolute; a row's endpoint is always one absolute path", found.Path)
	}
}

// The seam the Claude Code setup host uses answers from the same search, and refuses
// a kind that is not one of the three prerequisites rather than searching for it.
func TestResolvePrerequisiteExecutableRefusesAnUnknownKind(t *testing.T) {
	if path, ok := ResolvePrerequisiteExecutable(quietLog(), seam.CredentialSourceKindEnv); ok || path != "" {
		t.Errorf("an env kind resolved to %q; only the three executable kinds are searchable", path)
	}
	if path, ok := ResolvePrerequisiteExecutable(quietLog(), seam.CredentialSourceKindCodexExecutable); ok || path != "" {
		t.Errorf("the codex kind resolved to %q here; it has its own search in codex_locate.go", path)
	}
}
