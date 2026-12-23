package dag

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type unusedReportCapture struct{ kind, text string }

func (r *unusedReportCapture) LogWorkerReport(_ context.Context, _ seam.LiveControlActor, kind, text string) (seam.DAGWorkerReport, error) {
	r.kind, r.text = kind, text
	return seam.DAGWorkerReport{}, nil
}

type unusedDAGControl struct {
	queries  []seam.DAGQuery
	commands []seam.DAGTaskCommand
}

func (c *unusedDAGControl) QueryDAG(_ context.Context, query seam.DAGQuery) (seam.DAGSnapshot, error) {
	c.queries = append(c.queries, query)
	return seam.DAGSnapshot{}, nil
}
func (*unusedDAGControl) CreateDAG(context.Context, seam.DAGCreateCommand) (seam.DAGMutation, error) {
	return seam.DAGMutation{}, nil
}
func (c *unusedDAGControl) ControlDAG(_ context.Context, command seam.DAGTaskCommand) (seam.DAGMutation, error) {
	c.commands = append(c.commands, command)
	return seam.DAGMutation{}, nil
}

func TestActionRoutesIgnoreUnusedFieldsAndLogCause(t *testing.T) {
	for _, tc := range []struct {
		action, args, ignored string
		logLines              int
	}{
		{"status", `{"action":"status","run_id":"run-1","text":"unused"}`, "[text]", 1},
		{"retry", `{"action":"retry","run_id":"run-1","task_id":"task-1","text":"unused"}`, "[text]", 1},
		{"stop_run", `{"action":"stop_run","run_id":"run-1","text":{"ignored":true}}`, "[text]", 1},
		{"log_suggested", `{"action":"log_suggested","text":"next","run_id":"run-1","detail":true}`, "[detail]", 2},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(old) })

			control, reports := &unusedDAGControl{}, &unusedReportCapture{}
			origin := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
				Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: "run-1", PrincipalID: "principal"},
			}}
			handler := Handler(Config{
				Lifetime: context.Background(), Store: &mergeCallerFixture{}, Control: control,
				ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
				Reports:    reports,
			})
			ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
				OperationID: "operation", ToolCallID: "call", StandingAgentID: "worker",
				ConfigRevision: seam.ConfigRevisionInt(1), AcceptedOrigin: origin,
			})
			result, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(tc.args)})
			log := logs.String()
			if err != nil || result.Content == "" || strings.Contains(result.Content, "field is not valid") ||
				strings.Contains(result.Content, "unused") ||
				strings.Count(log, "DAG tool ignored unused arguments") != tc.logLines ||
				!strings.Contains(log, tc.ignored) || !strings.Contains(log, "cause=field_not_used_by_action") || !strings.Contains(log, "receipt=true") ||
				tc.action == "log_suggested" && !strings.Contains(log, "cause=caller_run_id_repeated") {
				t.Fatalf("route returned ignored-field cause or failed to log it once: result=%+v err=%v log=%s", result, err, log)
			}
			switch tc.action {
			case "status":
				if len(control.queries) != 1 || control.queries[0].RunID != "run-1" {
					t.Fatalf("status route query=%+v", control.queries)
				}
			case "retry", "stop_run":
				if len(control.commands) != 1 || string(control.commands[0].Action) != tc.action || control.commands[0].RunID != "run-1" {
					t.Fatalf("%s route command=%+v", tc.action, control.commands)
				}
			case "log_suggested":
				wantKind := strings.TrimPrefix(tc.action, "log_")
				if reports.kind != wantKind || reports.text == "" {
					t.Fatalf("%s route report=%+v", tc.action, reports)
				}
			}
		})
	}

	var schema struct {
		AdditionalProperties bool `json:"additionalProperties"`
	}
	if err := json.Unmarshal(Definition().InputSchema, &schema); err != nil || !schema.AdditionalProperties {
		t.Fatalf("DAG tool schema blocks unused fields: schema=%s err=%v", Definition().InputSchema, err)
	}
	if !strings.Contains(Definition().Description, "Only unused text, detail, limit, before_sequence, decision, title, intent and reason fields are ignored and logged") {
		t.Fatalf("DAG tool description omits ignored-field behavior: %s", Definition().Description)
	}
}

func TestActionRoutesRefuseSelectorsThatWouldBroadenTheAction(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"stop_run_task_id", `{"action":"stop_run","run_id":"run-1","task_id":"task-1"}`, "field is not valid for stop_run: task_id"},
		{"retry_choice", `{"action":"retry","run_id":"run-1","task_id":"task-1","retry_choice":"pool-member"}`, "field is not valid for retry: retry_choice"},
		{"status_attempt_id", `{"action":"status","run_id":"run-1","attempt_id":"attempt-1"}`, "field is not valid for status: attempt_id"},
		{"stop_run_version", `{"action":"stop_run","run_id":"run-1","version":3}`, "field is not valid for stop_run: version"},
		{"retry_route", `{"action":"retry","run_id":"run-1","task_id":"task-1","route_model":{"pool_id":"other"}}`, "field is not valid for retry: route_model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := &unusedDAGControl{}
			handler := Handler(Config{
				Lifetime: context.Background(), Store: &mergeCallerFixture{}, Control: control,
				ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
				Reports:    &unusedReportCapture{},
			})
			ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
				OperationID: "operation", ToolCallID: "call", StandingAgentID: "worker",
				ConfigRevision: seam.ConfigRevisionInt(1),
				AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
					Producer: seam.WorkProducerIdentity{PrincipalID: "principal"},
				}},
			})
			_, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(tc.raw)})
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(control.commands) != 0 {
				t.Fatalf("route accepted a selector that broadens the action: err=%v commands=%+v args=%s", err, control.commands, tc.raw)
			}
		})
	}
}

func TestControlRoutesRefuseUnlistedFieldsAndCaseVariants(t *testing.T) {
	control := &unusedDAGControl{}
	handler := Handler(Config{
		Lifetime: context.Background(), Store: &mergeCallerFixture{}, Control: control,
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
		Reports:    &unusedReportCapture{},
	})
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "operation", ToolCallID: "call", StandingAgentID: "worker",
		ConfigRevision: seam.ConfigRevisionInt(1),
		AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
			Producer: seam.WorkProducerIdentity{PrincipalID: "principal"},
		}},
	})
	for _, tc := range []struct{ name, raw, want string }{
		{"stop_task_case", `{"action":"stop_run","run_id":"run-1","Task_ID":"task-1"}`, "use task_id"},
		{"stop_tasks", `{"action":"stop_run","run_id":"run-1","tasks":[{"key":"task-1"}]}`, "tasks"},
		{"retry_choice_case", `{"action":"retry","run_id":"run-1","task_id":"task-1","RETRY_CHOICE":"member"}`, "use retry_choice"},
		{"retry_model_binding", `{"action":"retry","run_id":"run-1","task_id":"task-1","model_binding_id":"other-account"}`, "model_binding_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(tc.raw)})
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(control.commands) != 0 {
				t.Fatalf("route accepted unlisted selector: err=%v commands=%+v args=%s", err, control.commands, tc.raw)
			}
		})
	}
}

func TestWorkerReportRouteRefusesForeignRunClaim(t *testing.T) {
	acceptedOrigin := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
		Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: "run-1", PrincipalID: "principal"},
	}}
	reports := &unusedReportCapture{}
	handler := Handler(Config{
		Lifetime: context.Background(), Store: &mergeCallerFixture{},
		Control: &unusedDAGControl{}, ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
		Reports: reports,
	})
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "operation", ToolCallID: "call", StandingAgentID: "worker",
		ConfigRevision: seam.ConfigRevisionInt(1), AcceptedOrigin: acceptedOrigin,
	})
	_, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(
		`{"action":"log_suggested","run_id":"other-run","text":"finished"}`,
	)})
	if err == nil || !strings.Contains(err.Error(), "must match the accepted DAG worker's run") || reports.kind != "" {
		t.Fatalf("report route accepted a foreign run claim: err=%v report=%+v", err, reports)
	}
}

func TestActionRoutesStillRefuseMissingOrInvalidUsedFields(t *testing.T) {
	handler := Handler(Config{
		Lifetime: context.Background(), Store: &mergeCallerFixture{}, Control: &unusedDAGControl{},
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
		Reports:    &unusedReportCapture{},
	})
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "operation", ToolCallID: "call", StandingAgentID: "worker",
		ConfigRevision: seam.ConfigRevisionInt(1),
		AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
			Producer: seam.WorkProducerIdentity{PrincipalID: "principal"},
		}},
	})
	for _, tc := range []struct{ raw, want string }{
		{`{}`, "Jobs system action is required; must be"},
		{`{"action":"log_suggested","run_id":"run-1"}`, "requires text"},
		{`{"action":"log_suggested","text":"finished","task_id":"task-1"}`, "field is not valid for log_suggested: task_id"},
		{`{"action":"log_completed","text":"finished"}`, "call the task_complete tool"},
		{`{"action":"spec_submit","title":"cap","tasks":[{"key":"task","standing_agent_id":"agent","instructions":"do","depends_on":[],"max_turns":0}]}`, "max_turns is 0; it must be 1 to 100"},
		{`{"action":"log_suggested","text":false}`, "invalid Jobs system arguments"},
		{`{"action":"spec_submit","title":"strict","tasks":[{"key":"task","standing_agent_id":"agent","instructions":"do","depends_on":[]}],"run_id":"not-used"}`, "field is not valid for spec_submit"},
	} {
		if _, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(tc.raw)}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("handler error=%v, want %q for %s", err, tc.want, tc.raw)
		}
	}
}
