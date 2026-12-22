package workspace

import (
	"context"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

// Finding the project root starts nothing the repository names, and still
// finds it when the repository names programs.
func TestResolveRunsNothingTheRepositoryNames(t *testing.T) {
	for _, route := range hostgittest.Routes() {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			r.Write("sub-folder/x", "x")
			root, err := Resolve(context.Background(), r.Dir+"/sub-folder")
			if ran := r.Ran(); ran != "" {
				t.Fatalf("the host started the repository's program (%s)", ran)
			}
			want, _ := os.Stat(r.Dir)
			got, statErr := os.Stat(root.Path)
			if err != nil || statErr != nil || !os.SameFile(want, got) || root.Source != SourceGitToplevel {
				t.Fatalf("root %+v, %v", root, err)
			}
		})
	}
}
