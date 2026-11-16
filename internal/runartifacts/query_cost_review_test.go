package runartifacts

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type costProposalRow struct {
	Seq        int64           `json:"seq"`
	Principal  string          `json:"principal_id"`
	OriginKind string          `json:"origin_kind"`
	Proposal   review.Proposal `json:"proposal"`
}

type costActionRow struct {
	Task       string    `json:"task_id"`
	Command    string    `json:"command_id"`
	Principal  string    `json:"principal_id"`
	ProposalID string    `json:"proposal_id"`
	RunID      string    `json:"run_id"`
	Action     string    `json:"action"`
	Request    string    `json:"request"`
	State      string    `json:"state"`
	Receipt    string    `json:"receipt"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func costDiff(path string, before, after []byte) review.FileDiff {
	diff := review.FileDiff{Path: path, Lines: []review.DiffLine{}}
	for i, line := range strings.Split(strings.TrimSuffix(string(before), "\n"), "\n") {
		n := i + 1
		diff.Lines = append(diff.Lines, review.DiffLine{Kind: "removed", Text: line, OldLine: &n})
		diff.Removed++
	}
	for i, line := range strings.Split(strings.TrimSuffix(string(after), "\n"), "\n") {
		n := i + 1
		diff.Lines = append(diff.Lines, review.DiffLine{Kind: "added", Text: line, NewLine: &n})
		diff.Added++
	}
	return diff
}

// writeReviewFile keeps one changeset per task in the run's review file: even
// tasks proposed (their files changed in the working tree), odd tasks landed
// with the landing action's receipt naming the commit.
func (f *costFixture) writeReviewFile(t testing.TB, base, landed string, before, after map[string][]byte, created time.Time) {
	t.Helper()
	file := struct {
		Proposals []costProposalRow `json:"proposals"`
		Actions   []costActionRow   `json:"actions"`
	}{Proposals: []costProposalRow{}, Actions: []costActionRow{}}
	for task := 0; task < f.shape.Tasks; task++ {
		snapshot := review.Snapshot{Semantics: review.FileSemantics{FileMode: true}, Repository: f.repo, BaseCommit: base}
		for n := 0; n < f.shape.FilesPerTask; n++ {
			path := fmt.Sprintf("pkg%02d/file%02d.go", task, n)
			snapshot.Files = append(snapshot.Files, review.FileChange{Path: path, Before: costImage(before[path]), After: costImage(after[path]),
				Index: costImage(before[path]), Diff: costDiff(path, before[path], after[path])})
		}
		raw, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		snapshot.Digest = costDigest(raw)
		id := fmt.Sprintf("proposal-%02d", task)
		state, revision := "proposed", int64(1)
		if task%2 == 1 {
			state, revision = "landed", 3
			file.Actions = append(file.Actions, costActionRow{Task: fmt.Sprintf("landing-%02d", task), Command: "command-" + id, Principal: "p", ProposalID: id,
				RunID: string(costRun), Action: "approve", Request: "{}", State: "completed", Receipt: fmt.Sprintf(`{"commit":%q}`, landed), CreatedAt: created, UpdatedAt: created})
		}
		file.Proposals = append(file.Proposals, costProposalRow{Seq: int64(task + 1), Principal: "p", OriginKind: "worker_proposal", Proposal: review.Proposal{
			ID: seam.OpaqueID(id), RunID: costRun, TaskID: seam.OpaqueID(fmt.Sprintf("task-%02d", task)), AttemptID: seam.OpaqueID(fmt.Sprintf("attempt-%02d", task)),
			StandingAgentID: seam.OpaqueID(fmt.Sprintf("agent-%d", task%4)), Intent: "change " + id, State: state, Revision: revision, CreatedAt: created, Snapshot: snapshot}})
	}
	if err := f.homes.Jobs.WriteSidecar(string(costRun), jobfiles.ReviewExt, file); err != nil {
		t.Fatal(err)
	}
}

// writeCommandJobs keeps the run's command jobs (each with output coverage)
// and the other command job files of a long-lived profile.
func (f *costFixture) writeCommandJobs(t testing.TB, created time.Time) {
	t.Helper()
	write := func(id string, upstream *seam.JobUpstream, output bool) {
		record := seam.JobRecord{JobTarget: seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: seam.OpaqueID(id + "-a")}, State: seam.JobTerminal, CreatedAt: created, UpdatedAt: created}
		record.Producer = seam.JobProducer{PrincipalID: "p", HostID: "host", Kind: "tool", Upstream: upstream}
		record.Command = seam.JobCommand{Command: "go", Args: []string{"test", "./..."}, Runtime: "native"}
		if output {
			record.Output = &seam.JobOutputCoverage{JobTarget: record.JobTarget, DurableThrough: 4096, RetainedBytes: 4096, ReservedBytes: 8192, ReservedChunks: 2, Closed: true, DrainComplete: true, LossReasons: []string{}}
		}
		body, _ := json.Marshal(map[string]any{"record": record})
		if err := f.homes.Jobs.Write(jobfiles.Job{ID: id, Kind: "command", Title: "go test", State: jobfiles.StateDone, CreatedAt: created, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < f.shape.RunCommandJobs; i++ {
		write(fmt.Sprintf("run-job-%03d", i), &seam.JobUpstream{RunID: costRun, TaskID: seam.OpaqueID(fmt.Sprintf("task-%02d", i%f.shape.Tasks))}, true)
	}
	for i := 0; i < f.shape.OtherJobFiles; i++ {
		write(fmt.Sprintf("other-job-%04d", i), &seam.JobUpstream{RunID: "other-run"}, i%2 == 0)
	}
}
