package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	exectool "github.com/jeffpierce/gormlin/internal/tools/exec"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

// This is a boundary-mapping check. No OS launch or production authority is
// exercised; the returned admission merely exposes what the handler received.
type capturedService struct {
	starts  int
	intent  seam.JobStartIntent
	process seam.JobProcessSpec
	cancels []seam.JobCancelCommand
	query   seam.JobOutputQuery
}

func (s *capturedService) Start(_ context.Context, in seam.JobStartIntent, spec seam.JobProcessSpec) (seam.JobAdmission, error) {
	s.starts++
	s.intent, s.process = in, spec
	return seam.JobAdmission{Job: seam.JobRecord{JobTarget: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}, ReceiptID: "authority-receipt", State: seam.JobAccepted}}, nil
}
func (*capturedService) List(context.Context, seam.JobControlActor, seam.JobListQuery) (seam.JobList, error) {
	return seam.JobList{}, nil
}
func (*capturedService) Status(context.Context, seam.JobControlActor, seam.JobTarget) (seam.JobStatus, error) {
	return seam.JobStatus{}, nil
}
func (s *capturedService) Output(_ context.Context, _ seam.JobControlActor, q seam.JobOutputQuery) (seam.JobOutputPage, error) {
	s.query = q
	return seam.JobOutputPage{RequestedCursor: q.Cursor}, nil
}
func (s *capturedService) Cancel(_ context.Context, c seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	s.cancels = append(s.cancels, c)
	return seam.JobCancelAdmission{}, nil
}

type capturingPolicy struct {
	origin   tools.Origin
	resource tools.Resource
}

func (p *capturingPolicy) Decide(_ context.Context, origin tools.Origin, _, _ string, resource tools.Resource) tools.Decision {
	p.origin, p.resource = origin, resource
	return tools.Decision{Allow: origin.Kind == "local-gui", Code: "ERR-TOOL-DENIED"}
}

func acceptedContext(kind string) context.Context {
	origin := &seam.AcceptedOrigin{Kind: kind, AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint:     seam.SurfaceEndpoint{EndpointID: "endpoint", Generation: 3, PrincipalID: "principal", HostID: "host"},
		AttachmentID: "attachment", AttachmentRevision: 2, ConversationID: "conversation",
	}}
	ctx := tools.WithOrigin(context.Background(), tools.Origin{Kind: "local-gui", ID: "fallback-must-not-be-used"})
	return tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "operation", StandingAgentID: "standing",
		ConfigRevision: seam.ConfigRevisionString("revision-7"), AcceptedOrigin: origin})
}

func TestBackgroundAdmissionAndJobsControlWire(t *testing.T) {
	service, policy := &capturedService{}, &capturingPolicy{}
	ctx := acceptedContext("local-gui")
	call := tools.ToolCall{ID: "start-call", Arguments: json.RawMessage(`{"command":"synthetic-executable","args":["argument-body"],"runtime":"ignored-direct-runtime","workdir":"C:/synthetic","background":true}`)}
	result, err := exectool.HandlerWithJobs(policy, exectool.Table{}, nil, service)(ctx, call)
	if err != nil {
		t.Fatal(err)
	}
	var admitted exectool.BackgroundResult
	if err := json.Unmarshal([]byte(result.Content), &admitted); err != nil {
		t.Fatal(err)
	}
	if admitted.ReceiptID != "authority-receipt" || admitted.State != seam.JobAccepted || strings.Contains(result.Content, "exit_code") {
		t.Fatal("admission replaced with an execution verdict")
	}
	p := service.intent.Producer
	if p.OperationID != "operation" || p.ToolCallID != "start-call" || p.StandingAgentID != "standing" || p.ConversationID != "conversation" || p.PrincipalID != "principal" || p.HostID != "host" || p.ConfigRevision.IsZero() {
		t.Fatal("producer provenance lost")
	}
	if service.intent.RequestDigest != "" || service.intent.Owner.PID != 0 {
		t.Fatal("tool invented authority-owned digest or owner")
	}
	if service.process.Executable != "synthetic-executable" || service.process.Workdir != "C:/synthetic" || len(service.process.Args) != 1 || service.process.Args[0] != "argument-body" {
		t.Fatal("prepared process mapping changed")
	}
	if service.intent.Command.Runtime != "ignored-direct-runtime" || service.intent.Command.ResolvedRuntime != "" {
		t.Fatal("requested runtime overwritten")
	}
	wire, _ := json.Marshal(service.intent)
	if strings.Contains(string(wire), `"env"`) {
		t.Fatal("environment entered durable intent")
	}

	handler := jobtools.Handler(policy, service)
	cancel := tools.ToolCall{ID: "cancel-call", Arguments: json.RawMessage(`{"action":"cancel","job_id":"job","job_attempt_id":"attempt","expected_revision":4}`)}
	for i := 0; i < 2; i++ {
		if _, err = handler(ctx, cancel); err != nil {
			t.Fatal(err)
		}
	}
	if len(service.cancels) != 2 || service.cancels[0].CommandID == "" || service.cancels[0].CommandID != service.cancels[1].CommandID {
		t.Fatal("cancel retry identity changed")
	}
	cancel.Arguments = json.RawMessage(`{"action":"cancel","job_id":"other","job_attempt_id":"other-attempt","expected_revision":5}`)
	if _, err = handler(ctx, cancel); err != nil {
		t.Fatal(err)
	}
	if service.cancels[2].CommandID != service.cancels[0].CommandID {
		t.Fatal("changed retry evaded authority conflict identity")
	}
	actor := service.cancels[0].Actor
	if actor.Endpoint.EndpointID != "endpoint" || actor.Endpoint.Generation != 3 || actor.OperationID != "operation" || actor.ToolCallID != "cancel-call" {
		t.Fatal("cancel actor mapping lost")
	}
	_, err = handler(ctx, tools.ToolCall{ID: "output-call", Arguments: json.RawMessage(`{"action":"output","job_id":"job","job_attempt_id":"attempt","cursor":32768,"max_bytes":1024}`)})
	if err != nil || service.query.Cursor != 32768 || service.query.MaxBytes != 1024 {
		t.Fatal("output byte cursor changed", err)
	}
}

func TestBackgroundGuardsDoNotCallAuthority(t *testing.T) {
	base := `{"command":"synthetic-executable","args":["argument"],"workdir":"C:/synthetic","background":true}`
	for _, tc := range []struct {
		name           string
		ctx            context.Context
		raw            string
		missingService bool
		code           seam.Code
	}{
		{"missing origin", context.Background(), base, false, jobtools.CodeOriginMissing},
		{"unsupported deadline", acceptedContext("local-gui"), strings.Replace(base, `"background":true`, `"background":true,"timeout_seconds":1`, 1), false, seam.CodeJobInvalid},
		{"missing service", acceptedContext("local-gui"), base, true, jobtools.CodeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &capturedService{}
			var port seam.CommandJobs = service
			if tc.missingService {
				port = nil
			}
			_, err := exectool.HandlerWithJobs(&capturingPolicy{}, exectool.Table{}, nil, port)(tc.ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(tc.raw)})
			var typed *jobtools.Error
			if !errors.As(err, &typed) || typed.Code != tc.code || service.starts != 0 {
				t.Fatalf("guard mismatch: %v; starts=%d", err, service.starts)
			}
		})
	}
}
