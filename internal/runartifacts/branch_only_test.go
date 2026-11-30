package runartifacts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func worktreeProposalJSON(t *testing.T, repo string) string {
	t.Helper()
	proposal := map[string]any{
		"task_id": "task", "attempt_id": "attempt",
		"snapshot": map[string]any{"repository": repo, "files": []map[string]string{{"path": "file.txt"}}},
		"worktree": seam.WorktreeOrigin{Repo: repo, Path: repo, Branch: "gormlin/run/task-a1"},
	}
	raw, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Released work is read from the branch alone: the checkout may be mid-removal,
// so neither git status nor a file read may touch it.
func TestReleasedWorkTouchesNoCheckoutFileOrStatus(t *testing.T) {
	repo, commit := branchWithDirtyCheckout(t)
	key := canonicalLocationID(repo, "workspace", "file.txt") + "\x00file.txt"
	run := func(state string) (pathObservation, *catalogTrace) {
		store := &Store{}
		trace := &catalogTrace{}
		out := store.observeRunPaths(context.Background(), "run", nil, nil,
			&runReview{proposals: []ProposalRow{{ID: "proposal", SnapshotJSON: worktreeProposalJSON(t, repo), State: state}}}, &catalogSnapshot{}, trace)
		return out[key], trace
	}
	observed, trace := run("landed")
	if trace.gitRuns != 0 || trace.repositories != 0 || observed.BranchCommit != commit || observed.Digest != digest([]byte("attempt bytes\n")) {
		t.Fatalf("released work read the checkout: git_runs=%d repositories=%d observed=%+v", trace.gitRuns, trace.repositories, observed)
	}
	// Control: an unreleased proposal still reads the live checkout, so the
	// counters above would have moved had the checkout been touched.
	observed, trace = run("proposed")
	if trace.gitRuns == 0 || observed.Digest != digest([]byte("uncommitted bytes\n")) {
		t.Fatalf("unreleased work did not read its checkout: git_runs=%d observed=%+v", trace.gitRuns, observed)
	}
}

func TestProposallessTerminalPublicationTouchesNoCheckout(t *testing.T) {
	repo, commit := branchWithDirtyCheckout(t)
	store := &Store{worktreeAttempts: fixedAttemptWorktree{origin: seam.WorktreeOrigin{Repo: repo, Path: repo, Branch: "gormlin/run/task-a1", AttemptTerminal: true}}}
	item := publishedVersion{Version: versionRecord{ID: "version", Intent: "workspace", Repository: repo, Path: "file.txt"}, Publication: "publication", Task: "task", Attempt: "attempt"}
	trace := &catalogTrace{}
	key := canonicalLocationID(repo, "workspace", "file.txt") + "\x00file.txt"
	observed := store.observeRunPaths(context.Background(), "run", []publishedVersion{item}, nil, &runReview{}, &catalogSnapshot{}, trace)[key]
	if trace.gitRuns != 0 || trace.repositories != 0 || observed.BranchCommit != commit {
		t.Fatalf("terminal publication read the checkout: git_runs=%d repositories=%d observed=%+v", trace.gitRuns, trace.repositories, observed)
	}
}

// A publication that retained a different, explicitly named repository is not
// attempt work: the attempt branch must not be substituted for its bytes.
func TestPublicationOfOtherRepositoryKeepsItsOwnState(t *testing.T) {
	repo, _ := branchWithDirtyCheckout(t)
	other := t.TempDir()
	gitRun(t, other, "init", "--quiet", "-b", "main")
	gitRun(t, other, "config", "user.name", "Fixture")
	gitRun(t, other, "config", "user.email", "fixture@example.invalid")
	gitRun(t, other, "config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(other, "file.txt"), []byte("other base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, other, "add", "--", "file.txt")
	gitRun(t, other, "commit", "--quiet", "-m", "other")
	if err := os.WriteFile(filepath.Join(other, "file.txt"), []byte("other edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &Store{worktreeAttempts: fixedAttemptWorktree{origin: seam.WorktreeOrigin{Repo: repo, Path: repo, Branch: "gormlin/run/task-a1", AttemptTerminal: true}}}
	item := publishedVersion{Version: versionRecord{ID: "version", Intent: "workspace", Repository: other, Path: "file.txt"}, Publication: "publication", Task: "task", Attempt: "attempt"}
	key := canonicalLocationID(other, "workspace", "file.txt") + "\x00file.txt"
	observed := store.observeRunPaths(context.Background(), "run", []publishedVersion{item}, nil, &runReview{}, &catalogSnapshot{}, &catalogTrace{})[key]
	if observed.BranchCommit != "" || observed.Digest != digest([]byte("other edit\n")) {
		t.Fatalf("explicit other repository was observed through the attempt branch: %+v", observed)
	}
}

func TestSupersededProposalKeepsAttemptUnreleased(t *testing.T) {
	rows := []ProposalRow{
		{ID: "original", State: "proposed", SnapshotJSON: `{"task_id":"task","attempt_id":"attempt"}`},
		{ID: "replacement", State: "rejected", SnapshotJSON: `{"task_id":"task","attempt_id":"attempt","supersedes_proposal_id":"original"}`},
	}
	if !unreleasedReviewAttempts(rows)["attempt"] {
		t.Fatal("a rejected replacement released an attempt whose superseded original is still proposed")
	}
	rows[0].State = "rejected"
	if unreleasedReviewAttempts(rows)["attempt"] {
		t.Fatal("every proposal rejected but the attempt is still unreleased")
	}
}
