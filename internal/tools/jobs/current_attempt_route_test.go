package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

type currentAttemptStore struct {
	seam.JobRepository
	record seam.JobRecord
	got    []seam.JobTarget
}

func (s *currentAttemptStore) Lookup(context.Context, seam.OpaqueID) (seam.JobRecord, error) {
	return s.record, nil
}
func (s *currentAttemptStore) Get(_ context.Context, target seam.JobTarget) (seam.JobRecord, error) {
	s.got = append(s.got, target)
	if target != s.record.JobTarget {
		return seam.JobRecord{}, &jobtools.Error{Code: seam.CodeJobMissing, Message: "job target was not found"}
	}
	return s.record, nil
}

type currentAttemptOutput struct {
	seam.JobOutputRepository
	target seam.JobTarget
}

func (o *currentAttemptOutput) Inspect(_ context.Context, target seam.JobTarget) (seam.JobOutputCoverage, error) {
	return seam.JobOutputCoverage{JobTarget: target}, nil
}
func (o *currentAttemptOutput) Read(_ context.Context, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	o.target = query.JobTarget
	return seam.JobOutputPage{Coverage: seam.JobOutputCoverage{JobTarget: query.JobTarget}}, nil
}

type unusedLauncher struct{ seam.JobProcessLauncher }

func TestJobsRouteUsesHostCurrentAttemptWhenOmitted(t *testing.T) {
	var routeLogs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&routeLogs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	record := seam.JobRecord{
		JobTarget: seam.JobTarget{JobID: "job-1", JobAttemptID: "attempt-current"},
		JobStartIntent: seam.JobStartIntent{
			Producer: seam.JobProducer{PrincipalID: "principal"},
			Owner:    seam.HostProcessIdentity{MachineID: "machine"},
		},
		State: seam.JobTerminal,
	}
	store, output := &currentAttemptStore{record: record}, &currentAttemptOutput{}
	var logs strings.Builder
	authority, err := jobcontrol.New(jobcontrol.Options{
		Store: store, OutputStore: output, Launcher: unusedLauncher{},
		Owner:  seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "owner"},
		Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := jobtools.Handler(nil, authority, nil)
	origin := &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint:       seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"},
		ConversationID: "conversation",
	}}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "operation", AcceptedOrigin: origin, ConfigRevision: seam.ConfigRevisionInt(1),
	})
	status, err := handler(ctx, tools.ToolCall{ID: "status-call", Arguments: json.RawMessage(
		`{"action":"status","job_id":"job-1"}`,
	)})
	if err != nil || !strings.Contains(status.Content, "attempt-current") {
		t.Fatalf("status result=%+v err=%v", status, err)
	}
	if len(store.got) != 1 || store.got[0] != record.JobTarget {
		t.Fatalf("status host target=%+v want=%+v", store.got, record.JobTarget)
	}
	_, err = handler(ctx, tools.ToolCall{ID: "output-call", Arguments: json.RawMessage(
		`{"action":"output","job_id":"job-1"}`,
	)})
	if err != nil || output.target != record.JobTarget {
		t.Fatalf("output host target=%+v want=%+v err=%v", output.target, record.JobTarget, err)
	}
	if strings.Count(logs.String(), "jobs query resolved current attempt") != 2 ||
		!strings.Contains(logs.String(), "attempt_id_omitted") ||
		!strings.Contains(logs.String(), "attempt-current") {
		t.Fatalf("current attempt resolution was not logged once per route: %s", logs.String())
	}
	if strings.Count(routeLogs.String(), "jobs read target resolved") != 2 ||
		strings.Count(routeLogs.String(), "job_attempt_id=attempt-current") != 3 ||
		strings.Count(routeLogs.String(), "cause=attempt_id_omitted") != 2 ||
		!strings.Contains(routeLogs.String(), `msg="jobs output credential redaction evaluated" module=tools.jobs operation_id=operation job_id=job-1 job_attempt_id=attempt-current`) {
		t.Fatalf("tool route logged the unresolved input instead of its host target: %s", routeLogs.String())
	}
	store.record.Producer.PrincipalID = "other-principal"
	_, err = handler(ctx, tools.ToolCall{ID: "foreign-call", Arguments: json.RawMessage(
		`{"action":"status","job_id":"job-1"}`,
	)})
	if err == nil || !strings.Contains(err.Error(), "job target was not found") || len(store.got) != 2 {
		t.Fatalf("current-attempt lookup crossed principal boundary: err=%v get_targets=%+v", err, store.got)
	}
	var schema struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(jobtools.Definition().InputSchema, &schema); err != nil {
		t.Fatalf("jobs schema is invalid: %v", err)
	}
	for _, required := range schema.Required {
		if required == "job_attempt_id" {
			t.Fatalf("jobs schema still requires job_attempt_id: %s", jobtools.Definition().InputSchema)
		}
	}
	if !strings.Contains(jobtools.Definition().Description, "optionally job_attempt_id; when omitted, they use the job's current attempt") {
		t.Fatalf("jobs tool still tells callers the current attempt is required: %s", jobtools.Definition().Description)
	}
}
