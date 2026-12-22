package runartifacts

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Publishing a commit and observing changed files start nothing the
// repository names. A blocked filter may make the observation fail.
func TestRunArtifactsRunNothingTheRepositoryNames(t *testing.T) {
	ctx := context.Background()
	for _, route := range append(hostgittest.Routes(), hostgittest.Textconv()) {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			_, _, statusErr := gitStatusChanges(ctx, r.Dir, []string{"a.txt"})
			_, changeErr := explicitGitChange(ctx, r.Dir, "a.txt")
			store := &Store{objects: objects.Store{Root: filepath.Join(t.TempDir(), "objects")}, sources: &keptSources{}}
			items, err := store.captureCommit(ctx, seam.RunArtifactCaller{}, r.Dir,
				seam.RunArtifactCommitInput{Commit: r.Git("rev-parse", "HEAD"), Paths: []string{"a.txt"}})
			if ran := r.Ran(); ran != "" {
				t.Fatalf("the host started the repository's program (%s)", ran)
			}
			if err != nil {
				t.Fatal(err)
			}
			if data, err := store.objects.Read(ctx, items[0].ref); err != nil || string(data) != "one\n" {
				t.Fatalf("published %q, %v", data, err)
			}
			t.Log(statusErr, changeErr)
		})
	}
	for _, route := range hostgittest.FetchRoutes() {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			store := &Store{objects: objects.Store{Root: filepath.Join(t.TempDir(), "objects")}, sources: &keptSources{}}
			_, err := store.captureCommit(ctx, seam.RunArtifactCaller{}, r.Dir,
				seam.RunArtifactCommitInput{Commit: hostgittest.MissingCommit, Paths: []string{"a.txt"}})
			if ran := r.Ran(); ran != "" || err == nil {
				t.Fatalf("the host started the repository's program (%s), %v", ran, err)
			}
		})
	}
}
