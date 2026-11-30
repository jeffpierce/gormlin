package dag

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorktreeDiscoveryFailureDoesNotPersistNone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	t.Setenv("GIT_ALLOW_PROTOCOL", "")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	workspace := t.TempDir()
	marker := filepath.Join(workspace, ".git")
	if err := os.WriteFile(marker, []byte("invalid gitdir"), 0600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	h, err := homestest.Open(t, t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: log}
	task := &taskDoc{ID: "task", Key: "task", State: "ready"}
	run := &runDoc{RunID: "run", Title: "fixture", State: "running", CreatedAt: now(),
		Workspace: &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: workspace}}, Tasks: []*taskDoc{task}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	if _, err = s.provisionWorktree(context.Background(), run, task, 1); err == nil {
		t.Fatal("broken Git marker was accepted as a non-repository")
	}
	if run.Isolation != "" {
		t.Fatalf("failed discovery persisted isolation %q", run.Isolation)
	}
	if err = s.read(run.RunID, func(saved *runDoc) error {
		if saved.Isolation != "" {
			t.Fatalf("failed discovery saved isolation %q", saved.Isolation)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "DAG worktree discovery failed") || !strings.Contains(logs.String(), "repository_discovery") {
		t.Fatalf("missing operator diagnostic: %s", logs.String())
	}
	if err = os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if wt, err := s.provisionWorktree(context.Background(), run, task, 1); err != nil || wt != nil || run.Isolation != "none" {
		t.Fatalf("retry after repair: worktree=%+v mode=%q error=%v", wt, run.Isolation, err)
	}
}
