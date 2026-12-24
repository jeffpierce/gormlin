package review

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

// Capturing a changeset and landing it start nothing the repository names.
func TestReviewRunsNothingTheRepositoryNames(t *testing.T) {
	ctx := context.Background()
	for _, route := range hostgittest.Routes() {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			snapshot, err := Capture(ctx, r.Dir, []string{"a.txt"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := UnifiedDiff(ctx, snapshot.Files[0]); err != nil {
				t.Fatal(err)
			}
			proposal := Proposal{ID: "scratch", Intent: "Land it", Snapshot: snapshot}
			if _, err := LandWithCoAuthors(ctx, proposal, nil, func(LandingReceipt) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if ran := r.Ran(); ran != "" {
				t.Fatalf("the host started the repository's program (%s)", ran)
			}
		})
	}
	for _, route := range hostgittest.FetchRoutes() {
		t.Run(route.Name, func(t *testing.T) {
			r := hostgittest.New(t)
			r.Arm(route)
			if _, err := committedImages(ctx, r.Dir, hostgittest.MissingCommit, []string{"a.txt"}); err == nil {
				t.Fatal("a missing commit was read")
			}
			if ran := r.Ran(); ran != "" {
				t.Fatalf("the host started the repository's program (%s)", ran)
			}
		})
	}
}
