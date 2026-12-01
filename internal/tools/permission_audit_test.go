package tools

import (
	"path/filepath"
	"testing"
)

func TestPermissionAuditRedactsOutsideWorkspacePaths(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	insidePath := filepath.Join(root, "source.txt")
	outsidePath := filepath.Join(outside, "private.txt")
	got := permissionAuditScopes([]string{"path:" + insidePath, "path:" + outsidePath}, []string{root})
	if got[0] != "path:"+insidePath || got[1] != "path:<outside-workspace>" {
		t.Fatalf("logged scopes=%v", got)
	}
}
