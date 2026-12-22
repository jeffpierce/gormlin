package artifact

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// afterDecision runs change once the permission decision on fs.read was made.
type afterDecision struct{ change func() }

func (a afterDecision) Evaluate(req toolperm.Request) toolperm.Verdict {
	if req.Subject() == "fs.read" && a.change != nil {
		defer a.change()
	}
	return toolperm.Verdict{Outcome: toolperm.Allow, Source: "default"}
}

func (afterDecision) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	return toolperm.Decision{}, nil
}

// An artifact is made from the file the permission decision was made about.
func TestArtifactReadsOnlyTheDecidedFile(t *testing.T) {
	for _, swapped := range []bool{false, true} {
		root := t.TempDir()
		for _, folder := range []string{"a", "other"} {
			if err := os.Mkdir(filepath.Join(root, folder), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, folder, "source.txt"), []byte("from "+folder), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		authority := afterDecision{}
		if swapped {
			authority.change = func() {
				if err := os.Rename(filepath.Join(root, "a"), filepath.Join(root, "aside")); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(root, "other"), filepath.Join(root, "a")); err != nil {
					t.Fatal(err)
				}
			}
		}
		result := registeredCall(t, root, testStore(t), nil, authority, map[string]any{"action": "create", "title": "file", "path": "a/source.txt"})
		if swapped != result.IsError || swapped && !strings.Contains(result.Content, "Try again") {
			t.Errorf("swapped=%t: %+v", swapped, result)
		}
	}
}
