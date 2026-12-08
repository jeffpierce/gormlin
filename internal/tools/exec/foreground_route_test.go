package exec

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

// retainedJobs answers a finished foreground command from a real retained
// job output store, so the preview, the cursors and the jobs output pages all
// come from the same bytes.
type retainedJobs struct {
	seam.ForegroundCommandJobs
	seam.CommandJobs
	out      *joboutput.Store
	job      seam.JobRecord
	coverage seam.JobOutputCoverage
}

func (r *retainedJobs) StartForeground(context.Context, context.Context, seam.JobStartIntent, seam.JobProcessSpec, seam.JobForegroundIntent) (seam.JobForegroundAdmission, error) {
	return seam.JobForegroundAdmission{JobAdmission: seam.JobAdmission{Job: r.job}}, nil
}

func (r *retainedJobs) WaitForeground(context.Context, seam.JobControlActor, seam.JobWaiterIdentity) (seam.JobForegroundResult, error) {
	job := r.job
	job.State, job.Outcome = seam.JobTerminal, seam.JobSucceeded
	coverage := r.coverage
	return seam.JobForegroundResult{Status: seam.JobStatus{Job: job, Output: &coverage}, Waiter: seam.JobWaiter{State: seam.JobWaiterTerminal}}, nil
}

func (r *retainedJobs) Output(ctx context.Context, _ seam.JobControlActor, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	return r.out.Read(ctx, query)
}

func retainedCommand(t *testing.T, offers func(seam.JobOutputCapture)) *retainedJobs {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.CloseWithin(ctx)
	})
	repo := jobs.NewStore(h, nil)
	out := joboutput.NewStore(h, objects.Store{}, repo, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "owner"}
	admitted, err := repo.Admit(context.Background(), seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", OperationID: "operation", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	capture, err := out.Open(context.Background(), admitted.Job.JobTarget, owner)
	if err != nil {
		t.Fatal(err)
	}
	offers(capture)
	coverage, err := capture.Finish(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	return &retainedJobs{out: out, job: admitted.Job, coverage: coverage}
}

// memoryRetainer is a result store that keeps the spilled text, as the host's does.
type memoryRetainer struct{ texts []string }

func (m *memoryRetainer) RetainText(_ context.Context, text string) (seam.ToolResultArtifactRef, error) {
	m.texts = append(m.texts, text)
	return seam.ToolResultArtifactRef{URI: fmt.Sprintf("artifact://%d", len(m.texts)), Size: int64(len(text))}, nil
}

func fullTierContext() context.Context {
	origin := &seam.AcceptedOrigin{Kind: "gui", AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"}, ConversationID: "conversation"}}
	return tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1", AcceptedOrigin: origin,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
}

// pageStream follows the jobs output route from cursor to the end and returns
// what it read of one stream, as the model would: text_utf8 only.
func pageStream(t *testing.T, ctx context.Context, service seam.CommandJobs, target seam.JobTarget, cursor int64, source seam.JobOutputSource) string {
	t.Helper()
	handler := jobtools.Handler(nil, service, nil)
	var got strings.Builder
	for pages := 0; ; pages++ {
		if pages > 1000 {
			t.Fatal("jobs output did not end")
		}
		result, err := handler(ctx, tools.ToolCall{ID: "read", Arguments: json.RawMessage(fmt.Sprintf(
			`{"action":"output","job_id":%q,"job_attempt_id":%q,"cursor":%d}`, target.JobID, target.JobAttemptID, cursor))})
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			NextCursor int64 `json:"next_cursor"`
			HasMore    bool  `json:"has_more"`
			Parts      []struct {
				Start  int64                `json:"start"`
				End    int64                `json:"end"`
				Source seam.JobOutputSource `json:"source"`
				Gap    bool                 `json:"gap"`
				Data   []byte               `json:"data_base64"`
				Text   *string              `json:"text_utf8"`
			} `json:"parts"`
		}
		if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
			t.Fatal(err)
		}
		for _, part := range page.Parts {
			if part.Gap {
				t.Fatalf("gap at %d-%d", part.Start, part.End)
			}
			if part.Text == nil || len(part.Data) != 0 {
				t.Fatalf("UTF-8 output part %d-%d came as base64 (text=%v, %d data bytes)", part.Start, part.End, part.Text != nil, len(part.Data))
			}
			if part.Source == source {
				got.WriteString(*part.Text)
			}
		}
		if !page.HasMore {
			return got.String()
		}
		if page.NextCursor <= cursor {
			t.Fatalf("cursor did not advance from %d", cursor)
		}
		cursor = page.NextCursor
	}
}

// Observed 2026-12-07 (Jeff): output past the inline ceiling came back as a
// head and tail with "Page each retained stream with mcp.read_result", a
// deferred tool. The result now names the jobs output action with this job's
// ids and the exact cursor where each stream's omitted part begins, and
// following it returns exactly what the preview left out, as text.
func TestForegroundTruncationNamesJobsOutputRouteAndExactCursor(t *testing.T) {
	var stdout, stderr strings.Builder
	service := retainedCommand(t, func(capture seam.JobOutputCapture) {
		for i := range 3000 {
			line := fmt.Sprintf("build step %04d compiled internal/package%04d\n", i, i)
			stdout.WriteString(line)
			capture.Offer(seam.JobStdout, []byte(line))
			if i%5 == 0 {
				warn := fmt.Sprintf("warning %04d: café déjà vu\n", i)
				stderr.WriteString(warn)
				capture.Offer(seam.JobStderr, []byte(warn))
			}
		}
	})
	ctx := fullTierContext()
	encoded, err := runForeground(ctx, service, service, seam.JobProducer{}, seam.JobParent{}, tools.ToolCall{ID: "call-1"}, Params{Command: "build"}, Prepared{}, &memoryRetainer{})
	if err != nil {
		t.Fatal(err)
	}
	var result ForegroundResult
	if err := json.Unmarshal([]byte(encoded.Content), &result); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encoded.Content, "mcp.read_result") {
		t.Fatalf("result still names the deferred mcp.read_result: %s", result.OutputReadAction)
	}
	if !strings.Contains(result.OutputReadAction, `action="output"`) || !strings.Contains(result.OutputReadAction, string(service.job.JobID)) ||
		result.OutputNextCursor == nil || result.StdoutOmittedCursor == nil || result.StderrOmittedCursor == nil {
		t.Fatalf("no jobs output route with cursors: action=%q next=%v stdout=%v stderr=%v", result.OutputReadAction, result.OutputNextCursor, result.StdoutOmittedCursor, result.StderrOmittedCursor)
	}
	if !strings.Contains(result.OutputReadAction, fmt.Sprintf("cursor=%d", *result.OutputNextCursor)) ||
		!strings.Contains(result.Stdout, fmt.Sprintf("jobs action=output job_id=%s cursor=%d", service.job.JobID, *result.StdoutOmittedCursor)) {
		t.Fatalf("route text does not carry its cursors: action=%q", result.OutputReadAction)
	}
	head := result.Stdout[:strings.Index(result.Stdout, "\n\n--- OUTPUT_TRUNCATED")]
	rest := pageStream(t, ctx, service, service.job.JobTarget, *result.StdoutOmittedCursor, seam.JobStdout)
	if head+"\n"+rest != stdout.String() {
		t.Fatalf("shown head (%d bytes) and the paged rest (%d bytes) are not the whole stdout (%d bytes); rest starts %q", len(head), len(rest), stdout.Len(), rest[:min(60, len(rest))])
	}
	errHead := result.Stderr[:strings.Index(result.Stderr, "\n\n--- OUTPUT_TRUNCATED")]
	errRest := pageStream(t, ctx, service, service.job.JobTarget, *result.StderrOmittedCursor, seam.JobStderr)
	if errHead+"\n"+errRest != stderr.String() {
		t.Fatalf("stderr head and paged rest are not the whole stderr; rest starts %q", errRest[:min(60, len(errRest))])
	}
}
