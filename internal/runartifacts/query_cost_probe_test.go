package runartifacts

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// timedSources counts and times every call the catalog makes into its owners;
// extra moves the review book's change count as a review write would.
type timedSources struct {
	OwnedRunSources
	mu    sync.Mutex
	calls map[string]int
	spent map[string]time.Duration
	extra uint64
}

func (t *timedSources) ReviewChanges() uint64 { return t.OwnedRunSources.ReviewChanges() + t.extra }

func (t *timedSources) note(name string, started time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls[name]++
	t.spent[name] += time.Since(started)
}
func (t *timedSources) RunReview(ctx context.Context, p string, run seam.OpaqueID) (RunReviewRows, error) {
	defer t.note("RunReview", time.Now())
	rows, err := t.OwnedRunSources.RunReview(ctx, p, run)
	rows.Changes += t.extra
	return rows, err
}
func (t *timedSources) LogExports(ctx context.Context, p string, run seam.OpaqueID) ([]LogExportRow, error) {
	defer t.note("LogExports", time.Now())
	return t.OwnedRunSources.LogExports(ctx, p, run)
}
func (t *timedSources) Publications(ctx context.Context, run seam.OpaqueID) ([]json.RawMessage, error) {
	defer t.note("Publications", time.Now())
	return t.OwnedRunSources.Publications(ctx, run)
}

func (t *timedSources) report() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	names := make([]string, 0, len(t.calls))
	for name := range t.calls {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s x%d %.1fms", name, t.calls[name], float64(t.spent[name].Microseconds())/1000))
	}
	return strings.Join(parts, "; ")
}

// BenchmarkRunArtifactRead times the page's read against a run of 30 tasks
// (90 changed files, 15 landed and 15 proposed changesets with full file
// images), 10 command jobs of the run and 1,000 other job files.
//
//	go test -run xxx -bench RunArtifactRead -benchtime 20x ./internal/runartifacts
func BenchmarkRunArtifactRead(b *testing.B) {
	shape := costShape{Tasks: 30, FilesPerTask: 3, RunCommandJobs: 10, OtherJobFiles: 1000, FileBytes: 8 << 10}
	f := newCostFixture(b, shape)
	owned := f.store.sources.(OwnedRunSources)
	timed := &timedSources{OwnedRunSources: owned, calls: map[string]int{}, spent: map[string]time.Duration{}}
	f.store.sources = timed
	f.query(b, true) // the dag registry and jobs index load once per process
	other := 0
	scenarios := []struct {
		name    string
		refresh bool
		before  func()
	}{
		{"unchanged", false, func() {}},
		{"other_job_file_written", false, func() {
			other++
			if err := f.homes.Jobs.Write(jobfiles.Job{ID: fmt.Sprintf("bench-other-%d", other), Kind: "goal", State: jobfiles.StateRunning, CreatedAt: time.Now(), Body: []byte(`{}`)}); err != nil {
				b.Fatal(err)
			}
		}},
		{"evidence_changed", false, func() { f.store.evidenceChanged(costRun) }},
		{"review_count_moved", false, func() { timed.extra++ }},
		{"refresh_working_tree", true, func() {}},
		{"refresh_and_review_count_moved", true, func() { timed.extra++ }},
	}
	for _, scenario := range scenarios {
		b.Run(scenario.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				scenario.before()
				b.StartTimer()
				f.query(b, scenario.refresh)
			}
			b.StopTimer()
			b.Logf("%s: %s", scenario.name, f.lastRead())
		})
	}
	b.Logf("owner calls over the whole benchmark: %s", timed.report())
}
