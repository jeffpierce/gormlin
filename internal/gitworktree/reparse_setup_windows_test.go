//go:build windows

package gitworktree

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

func TestCreateUnlinksExternalJunctionLeftByCheckout(t *testing.T) {
	ctx := context.Background()
	repo, hooks, canary, dest := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if output, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	hostgittest.Isolate(t, t.TempDir())
	git("init", "--quiet", "-b", "main")
	for name, body := range map[string]string{"f.txt": "x\n", ".gitattributes": "f.txt filter=link\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "f.txt", ".gitattributes")
	git("-c", "user.name=w", "-c", "user.email=w@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "base")
	const marker = "setup must not touch this"
	if err := os.WriteFile(filepath.Join(canary, "keep.txt"), []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GORMLIN_TEST_WORKTREE_CANARY", canary)
	// The user's own content filter makes the junction while git checks out.
	filter := "#!/bin/sh\ncat\nexec powershell.exe -NoProfile -NonInteractive -Command 'New-Item -ItemType Junction -Path linked -Target $env:GORMLIN_TEST_WORKTREE_CANARY -ErrorAction Stop | Out-Null' </dev/null >&2\n"
	if err := os.WriteFile(filepath.Join(hooks, "link"), []byte(filter), 0o755); err != nil {
		t.Fatal(err)
	}
	git("config", "--global", "filter.link.smudge", "sh "+filepath.ToSlash(filepath.Join(hooks, "link")))
	base, ok, err := Inspect(ctx, nil, repo)
	if err != nil || !ok {
		t.Fatalf("Inspect: %v %v", ok, err)
	}
	var rows bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&rows, nil))
	path := filepath.Join(dest, "worker")
	if _, err := Create(ctx, logger, base, path, "task"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(canary, "keep.txt"))
	if err != nil || string(got) != marker {
		t.Fatalf("setup touched the target: %q %v", got, err)
	}
	junction := filepath.Join(path, "linked")
	if _, err := os.Lstat(junction); !os.IsNotExist(err) {
		t.Fatalf("external junction still present after creation: %v", err)
	}
	type event struct {
		Level, Phase, Path string
		ExternalLinks      []string `json:"external_links"`
	}
	warned := false
	for _, line := range bytes.Split(rows.Bytes(), []byte{'\n'}) {
		var e event
		if json.Unmarshal(line, &e) == nil && e.Level == "WARN" && e.Phase == "setup" &&
			e.Path != "" && samePath(e.Path, path) && len(e.ExternalLinks) == 1 {
			link, target, ok := strings.Cut(e.ExternalLinks[0], " -> ")
			warned = ok && samePath(link, junction) && samePath(target, canary)
		}
	}
	if !warned {
		t.Fatalf("setup WARN did not name junction and target: %s", rows.String())
	}
}
