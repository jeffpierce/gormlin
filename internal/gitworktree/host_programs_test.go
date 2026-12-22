package gitworktree

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

// A sandboxed Project command may write the repository's .git. Nothing it can
// put there starts a program when the host then makes, reads, merges or
// removes a worktree. Results may be errors; the marker is what matters.
func TestHostWorktreeCommandsRunNothingTheRepositoryNames(t *testing.T) {
	ctx, log := context.Background(), quietLog()
	for _, route := range hostgittest.Routes() {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			base, found, err := Inspect(ctx, log, r.Dir)
			if err != nil || !found {
				t.Fatalf("Inspect: %v %v", found, err)
			}
			step := func(what string, err error) {
				t.Helper()
				if ran := r.Ran(); ran != "" {
					t.Errorf("%s started the repository's program (%s)", what, ran)
				}
				t.Logf("%s: %v", what, err)
			}
			step("Inspect", nil)
			_, _, err = ChangedPaths(ctx, log, base.Repo, base.Commit)
			step("ChangedPaths", err)
			_, err = UncommittedPathCount(ctx, log, base.Repo)
			step("UncommittedPathCount", err)
			path := filepath.Join(filepath.Dir(r.Dir), "wt")
			_, err = Create(ctx, log, base, path, "task")
			step("Create", err)
			step("Discard", Discard(ctx, log, base.Repo, path, "task", base.Commit))
			_, err = Merge(ctx, log, base.Repo, base.Ref, base.Commit, "again")
			step("Merge", err)
		})
	}
	for _, route := range hostgittest.MergeRoutes() {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			r.Git("checkout", "-q", "-f", "main")
			r.Ran()
			base, _, err := Inspect(ctx, log, r.Dir)
			if err != nil {
				t.Fatal(err)
			}
			_, _, startErr := ResolveStart(ctx, log, base, []Predecessor{{Task: "side", Branch: "side"}})
			_, mergeErr := Merge(ctx, log, base.Repo, base.Ref, "side", "land")
			if ran := r.Ran(); ran != "" {
				t.Errorf("a merge started the repository's program (%s)", ran)
			}
			t.Log(startErr, mergeErr)
		})
	}
	for _, route := range hostgittest.FetchRoutes() {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			base, _, err := Inspect(ctx, log, r.Dir)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = ResolveStart(ctx, log, base, []Predecessor{{Task: "gone", Branch: "gone", DiscardedTip: hostgittest.MissingCommit}})
			if ran := r.Ran(); ran != "" {
				t.Errorf("reading a missing commit started the repository's program (%s)", ran)
			}
			t.Log(err)
		})
	}
}
