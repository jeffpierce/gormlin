package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTierReceiptUnresolvedWriteNamesCauseWithoutTierAdvice(t *testing.T) {
	reason := "workspace write target could not be resolved (entry /project/L1: EvalSymlinks: too many links)"
	want := "fs write is refused: " + reason + ". The path (or a link or junction on it) could not be followed, so the write was refused."
	got := tierRefusalSentence(Origin{}, seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		"fs", "write", ActionWorkspaceWrite, reason)
	if got != want || strings.Contains(got, "tier") || strings.Contains(got, "change the tier") {
		t.Fatalf("unresolved write refusal = %q, want %q", got, want)
	}
}

func TestTierReceiptUnresolvedPathTextDoesNotSelectChildTierAdvice(t *testing.T) {
	reason := "workspace write target could not be resolved (entry /project/child-DAG/L1: EvalSymlinks: too many links)"
	got := tierRefusalSentence(Origin{}, seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		"fs", "write", ActionWorkspaceWrite, reason)
	if !strings.Contains(got, "The path (or a link or junction on it) could not be followed") ||
		strings.Contains(got, "permitted child tier") {
		t.Fatalf("path text selected child-tier refusal: %q", got)
	}
}

func TestResolveProjectWritePathJoinsResolverCausesOnceOnOneLine(t *testing.T) {
	// The walk names each parent by where it really lies, so the entry it could not
	// follow has the temp folder's long, unlinked name: GitHub's Windows runner has
	// it as RUNNER~1, macOS behind a link.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(root, "L1"), filepath.Join(root, "L2")
	if err := os.Symlink(second, first); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(first, second); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	resolveErr := errorForPath(t, first, filepath.EvalSymlinks)
	localErr := errorForPath(t, first, pathid.ResolveLocal)
	got, entry, err := resolveProjectWritePath(filepath.Join(first, "x"), []string{root})
	if err == nil || got != "" || entry != first {
		t.Fatalf("loop resolution = (%q, %q, %v), want unresolved parent %q", got, entry, err, first)
	}
	want := resolveErr.Error()
	if resolveErr.Error() != localErr.Error() {
		want += "; " + localErr.Error()
	}
	if err.Error() != want || strings.Contains(err.Error(), "\n") {
		t.Fatalf("resolver cause = %q, want one-line %q", err, want)
	}
}

func errorForPath(t *testing.T, path string, resolve func(string) (string, error)) error {
	t.Helper()
	_, err := resolve(path)
	if err == nil {
		t.Fatalf("%s unexpectedly resolved", path)
	}
	return err
}
