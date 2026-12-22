//go:build windows || darwin || linux

package cef

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"github.com/jeffpierce/gormlin/internal/tools/fs"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// The page of a folder shows what the fs tool's list would read there: not the
// name of a credential entry, nor of a link that leads out of the project. It
// says how many it left out, as the list does.
func TestProjectFolderPageLeavesOutWhatTheListRefuses(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home") // the project is the home folder
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	outside := filepath.Join(base, "outside")
	for _, path := range []string{filepath.Join(home, "ordinary.txt"), filepath.Join(home, "folder", "x.txt"),
		filepath.Join(home, ".ssh", "id_test"), filepath.Join(home, ".netrc"), filepath.Join(outside, "o.txt")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "way-out")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v: %s", err, out)
		}
	} else if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{home}, nil, tools.CredentialSources{}))
	var gate FileNavigationGate
	family := &browsertools.Family{GuardFileNavigation: func(_ context.Context, next func(string, bool) (*localfile.Opened, error)) { gate = next },
		AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil },
		Navigation: func(context.Context, string, string) seam.BrowserNavigationReceipt {
			return seam.BrowserNavigationReceipt{Outcome: "issued"}
		}}
	if _, err := family.Dispatch(ctx, tools.ToolCall{Name: "browser", Arguments: []byte(`{"action":"reload"}`)}); err != nil || gate == nil {
		t.Fatalf("the action set no gate: %v", err)
	}
	address := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(home), "/")}).String()
	file, err := gate(address, true)
	if err != nil {
		t.Fatal(err)
	}
	out, err := openedFileResponse(file, address, "")
	if err != nil {
		t.Fatal(err)
	}
	page := string(out.body)
	for _, shown := range []string{">ordinary.txt<", ">folder/<"} {
		if !strings.Contains(page, shown) {
			t.Errorf("the page lacks %s: %s", shown, page)
		}
	}
	for _, hidden := range []string{".ssh", ".netrc", "way-out"} {
		if strings.Contains(page, hidden) {
			t.Errorf("the page shows %s: %s", hidden, page)
		}
	}
	listed, err := fs.List(workspace.WithRoot(ctx, workspace.Root{Path: home}), map[string]any{"pattern": "*"})
	if err != nil {
		t.Fatal(err)
	}
	const notice = "3 entries lead outside the project folder and the folders the operator added, or into a credential location; project mode did not read them"
	if !strings.Contains(listed.Content, notice) || !strings.Contains(page, notice) {
		t.Errorf("the list and the page do not say the same was left out:\n%s\n%s", listed.Content, page)
	}
}
