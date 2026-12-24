package gitworktree

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The line of a removed worktree says how many ignored files went with it,
// and a folder with very many is not walked to its end.
func TestDiscardSaysHowManyIgnoredFilesItRemoved(t *testing.T) {
	for want, files := range map[string]int{"3": 3, "1000+": maxIgnoredCount + 5} {
		t.Run(want, func(t *testing.T) {
			base, wt, repoGit, _ := workerTree(t)
			// The rules of .git/info/exclude hold in every worktree of the repository.
			exclude := repoGit("rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
			if err := os.WriteFile(exclude, []byte(".reviewtmp/\nCLAUDE.md\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			writeFile(t, wt.Path, "CLAUDE.md", "copied by the host\n")
			dir := filepath.Join(wt.Path, ".reviewtmp")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for i := range files {
				writeFile(t, dir, fmt.Sprintf("%d.txt", i), "x")
			}
			var log bytes.Buffer
			if err := Discard(context.Background(), slog.New(slog.NewTextHandler(&log, nil)), base.Repo, wt.Path, wt.Branch, base.Commit); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(log.String(), "ignored_files_removed="+want+" ") {
				t.Fatalf("log = %s", log.String())
			}
		})
	}
}
