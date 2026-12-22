package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// A page file that is a hard link to a credential file is refused by what the
// file is; an ordinary file with two names, a folder and a missing page open.
func TestProjectFilePageRefusesAHardLinkToACredentialFile(t *testing.T) {
	fx := newFileTabFixture(t)
	key := filepath.Join(filepath.Dir(fx.project), "home", ".ssh", "id_test")
	page := filepath.Join(fx.project, "page.html")
	for _, path := range []string{key, page} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	linked := filepath.Join(fx.project, "linked.html")
	for from, to := range map[string]string{key: linked, page: filepath.Join(fx.project, "second.html")} {
		if err := os.Link(from, to); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture's boundary was made before the credential folder was.
	ctx := tools.WithReadBoundary(fx.ctx, tools.NewReadBoundary([]string{fx.project}, nil, tools.CredentialSources{}))
	f := &Family{}
	for _, name := range []string{"page.html", "second.html", "missing.html", ""} {
		if err := f.refuseFileDocument(ctx, "read_page", "navigation", fileTabURL(filepath.Join(fx.project, name))); err != nil {
			t.Fatalf("%q was refused: %v", name, err)
		}
	}
	err := f.refuseFileDocument(ctx, "read_page", "navigation", fileTabURL(linked))
	if err == nil || !strings.Contains(err.Error(), "linked.html") || !strings.Contains(err.Error(), "hard link to a file inside one (SSH keys)") ||
		!strings.Contains(err.Error(), "only full access reads them") {
		t.Fatalf("hard link to a key: %v", err)
	}
}
