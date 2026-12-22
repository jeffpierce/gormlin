package browser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The page of a folder judges the links of the folder that is open. Its name
// leads by then to another folder of the project, where the link that leads
// out is a plain folder, and the one that leads inside leads out.
func TestFolderPageJudgesTheLinksOfTheOpenFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	project, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	sub, other := filepath.Join(project, "sub"), filepath.Join(project, "other")
	for _, folder := range []string{sub, filepath.Join(other, "way-out"), outside} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		t.Helper()
		if runtime.GOOS == "windows" {
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
				t.Fatalf("mklink /J: %v: %s", err, out)
			}
		} else if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	link(outside, filepath.Join(sub, "way-out"))
	link(project, filepath.Join(sub, "way-in"))
	link(outside, filepath.Join(other, "way-in"))
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{project}, nil, tools.CredentialSources{}))
	var gate func(string, bool) (*localfile.Opened, error)
	f := &Family{GuardFileNavigation: func(_ context.Context, next func(string, bool) (*localfile.Opened, error)) { gate = next }}
	f.guardFileNavigation(ctx, "reload")
	folder, err := gate(fileTabURL(sub), true)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	testHookBeforeEntries = func() {
		if err := os.Rename(sub, sub+"-aside"); err != nil {
			t.Fatal(err)
		}
		link(other, sub)
	}
	t.Cleanup(func() { testHookBeforeEntries = nil })
	listing, err := folder.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].Name() != "way-in" || listing.Notice == "" {
		t.Fatalf("listed %v, notice %q", listing.Entries, listing.Notice)
	}
}
