//go:build windows

package exec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Windows closes a protected place by its path as well: a name a file had
// before it was protected stays open. So the launch is refused.
func TestProjectWindowsHardLinkMadeBeforeProtection(t *testing.T) {
	for name, denied := range map[string]string{"file": `s\k`, "folder": "s"} {
		t.Run(name, func(t *testing.T) {
			w := newProjectWorld(t)
			secret, alias := filepath.Join(w.project, "s", "k"), filepath.Join(w.project, "alias")
			w.file(t, secret, "fixture-credential")
			hardLinkWindows(t, secret, alias)
			// An ordinary file with several names, one of them out of reach.
			w.file(t, filepath.Join(w.sibling, "store.js"), "ordinary")
			hardLinkWindows(t, filepath.Join(w.sibling, "store.js"), filepath.Join(w.project, "index.js"))
			w.expect(t, map[string]bool{"read=alias": true, "read=index.js": true})

			w.rules = append(w.rules, seam.PermissionRule{Agent: "*", Scope: "path:" + filepath.Join(w.project, denied), Subject: "fs.read", Level: seam.PermissionDeny})
			prepared, err := w.tool.Prepare(w.ctx(t), Params{Command: filepath.Join(w.project, "child.exe"), Args: []string{"-test.run=^$"}})
			if err == nil {
				prepared.Release()
				t.Fatalf("the command started: %v", w.try(t, "read=alias", "read="+secret))
			}
			var typed seam.TypedError
			if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "protected_file_has_other_name" ||
				!strings.Contains(typed.Message, `"`+secret+`"`) || !strings.Contains(typed.Message, `"`+alias+`"`) {
				t.Fatalf("refused for another reason: %v", err)
			}
			t.Log(typed.Message)
			if err := os.Remove(alias); err != nil {
				t.Fatal(err)
			}
			w.expect(t, map[string]bool{"read=index.js": true, "read=" + secret: false})
		})
	}
}

func hardLinkWindows(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Link(from, to); err != nil {
		t.Fatal(err)
	}
}
