package dag

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A linked worktree's HEAD is passed on only as a validated ref or commit ID;
// anything else is a closed problem name, never the file's contents or path.
func TestWorktreeHeadPassesOnlyValidatedRefs(t *testing.T) {
	commit := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, gitFile, head string
		want                headRead
	}{
		{"branch", "", "ref: refs/heads/dag/run/task-1\n", headRead{ref: "refs/heads/dag/run/task-1"}},
		{"detached", "", commit + "\n", headRead{commit: commit}},
		{"ref with a path in it", "", "ref: refs/heads/x /home/someone/secret\n", headRead{problem: "HEAD names a malformed ref"}},
		{"ref outside heads", "", "ref: refs/remotes/origin/x\n", headRead{problem: "HEAD names a malformed ref"}},
		{"garbage", "", "token=abc123 /srv/private\n", headRead{problem: "HEAD holds no ref or commit ID"}},
		{"no gitdir line", "not a gitdir /srv/private", "", headRead{problem: ".git file has no gitdir line"}},
		{"unreadable", "gitdir: /nonexistent/private/worktree", "", headRead{problem: "HEAD is unreadable"}},
	} {
		dir := t.TempDir()
		if tc.gitFile != "" {
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(tc.gitFile), 0o600); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte(tc.head), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := worktreeHead(dir); got != tc.want {
			t.Errorf("%s: got %+v want %+v", tc.name, got, tc.want)
		}
	}
	if tipText("", errors.New("git: fatal: /srv/private")) != "unreadable" || tipText("not-a-sha", nil) != "malformed commit ID" || tipText(commit, nil) != commit {
		t.Error("tipText passes on more than a commit ID")
	}
}

// The moved-branch cause names only validated values, and malformed HEAD
// metadata comes first as a typed cause. Real logger; no git repository, so
// both branch tips are unreadable.
func TestMovedBranchCauseKeepsPrivateMetadataOut(t *testing.T) {
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	s := &Store{log: log}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("secret-token /srv/private/path\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	run := &runDoc{RunID: "run", WorktreeBase: &gitworktree.Base{Repo: repo, Commit: "base"}}
	a := &attemptDoc{ID: "attempt", Worktree: &worktreeDoc{Branch: "dag/run/task", Path: dir}}
	named := s.nameMovedBranch(context.Background(), run, a, errors.New(branchMovedMarker))
	text := named.Error()
	for _, private := range []string{"secret-token", "/srv/private", dir, repo, "fatal"} {
		if strings.Contains(text, private) {
			t.Errorf("cause holds %q: %s", private, text)
		}
	}
	var typedErr seam.TypedError
	if !errors.As(named, &typedErr) || typedErr.UnderlyingCause.Type != causeWorktreeMetadata {
		t.Fatalf("no typed metadata cause: %v", named)
	}
	_, u := startDAGUnit(context.Background(), log, unitWorktreeOffer)
	end := classifyOffer("offer_failed", "", named, true, nil)
	end.apply(u)
	u.End(new(error))
	lines := unitLines(read(), unitWorktreeOffer)
	if len(lines) != 1 {
		t.Fatalf("lines=%d", len(lines))
	}
	cause, _ := lines[0]["cause"].(map[string]any)
	if cause["type"] != causeWorktreeMetadata {
		t.Errorf("event cause: %v", cause)
	}
	if testing.Verbose() {
		t.Logf("cause text: %s", text)
		t.Logf("event cause: type=%v detail=%v chain=%v", cause["type"], cause["detail"], cause["chain"])
	}
}
