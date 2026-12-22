package credentialpaths

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func shortName(t *testing.T, path string) string {
	t.Helper()
	long, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(long, &buffer[0], uint32(len(buffer)))
	if err != nil || n == 0 {
		t.Fatalf("short name of %s: %v", path, err)
	}
	short := windows.UTF16ToString(buffer[:n])
	t.Logf("%s is %s", path, short)
	return short
}

// 8.3 names and another letter case name the same folders, for the grant and
// for a protected location that takes it away.
func TestSharedGitFolderKnowsShortNames(t *testing.T) {
	project, common, admin := linkedWorktree(t)
	put(t, filepath.Join(project, ".git"), "gitdir: "+shortName(t, admin)+"\n")
	put(t, filepath.Join(admin, "gitdir"), strings.ToUpper(filepath.Join(shortName(t, project), ".git"))+"\n")
	boundary, err := ProjectBoundary(shortName(t, project), nil, "agent:test", Sources{})
	if err != nil || boundary.SharedGit != common || len(boundary.Added) != 1 || boundary.Added[0] != common {
		t.Fatalf("want %s: %+v %v", common, boundary, err)
	}
	protected := func() ([]string, error) { return []string{shortName(t, filepath.Dir(common))}, nil }
	boundary, err = ProjectBoundary(project, []seam.PermissionRule{}, "agent:test", Sources{EnrolledFiles: protected})
	if err != nil || boundary.SharedGit != "" || len(boundary.Added) != 0 {
		t.Fatalf("a protected folder was shared: %+v %v", boundary, err)
	}
}
