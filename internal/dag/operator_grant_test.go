package dag

import (
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedDAGGrantWithWorktreeDoesNotChangeOriginalRoot(t *testing.T) {
	root := t.TempDir()
	wt := t.TempDir()
	real, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	original := &seam.OperatorGrantSnapshot{WorkspaceRoot: root, PermissionCeiling: seam.PermissionTierProject}
	run := &runDoc{OperatorGrant: original}
	got, err := taskOperatorGrant(run, &worktreeDoc{Path: wt})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.WorkspaceRoot != root || got.ExecutionWorkspaceRoot != real || got.PermissionCeiling != seam.PermissionTierProject || original.ExecutionWorkspaceRoot != "" {
		t.Fatalf("invalid worktree cap: %+v", got)
	}
}
