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
	}{
		{"status", `{"action":"status","run_id":"run-1","task_id":"unused-task"}`, "[task_id]"},
		{"retry", `{"action":"retry","run_id":"run-1","task_id":"task-1","text":"unused"}`, "[text]"},
		{"stop_run", `{"action":"stop_run","run_id":"run-1","text":"unused"}`, "[text]"},
		{"log_completed", `{"action":"log_completed","text":"finished","run_id":"unused-run","task_id":"unused-task"}`, "[run_id task_id]"},
		{"log_suggested", `{"action":"log_suggested","text":"next","run_id":"unused-run"}`, "[run_id]"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(old) })

			control, reports := &unusedDAGControl{}, &unusedReportCapture{}
			handler := Handler(Config{
				Lifetime: context.Background(), Store: &mergeCallerFixture{}, Control: control,
				ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
				Reports:    reports,
			})
			ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
				OperationID: "operation", ToolCallID: "call", StandingAgentID: "worker",
				ConfigRevision: seam.ConfigRevisionInt(1),
				AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
					Producer: seam.WorkProducerIdentity{PrincipalID: "principal"},
				}},
			})
			result, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(tc.args)})
			log := logs.String()
			if err != nil || result.Content == "" || strings.Contains(result.Content, "field is not valid") ||
				strings.Contains(result.Content, "unused") ||
				strings.Count(log, "DAG tool ignored unused arguments") != 1 ||
				!strings.Contains(log, tc.ignored) || !strings.Contains(log, "cause=field_not_used_by_action") {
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
			case "log_completed", "log_suggested":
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
	if !strings.Contains(Definition().Description, "Fields unused by an action are ignored and logged") {
		t.Fatalf("DAG tool description omits ignored-field behavior: %s", Definition().Description)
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
		{`{"action":"log_completed","run_id":"unused-run"}`, "requires text"},
		{`{"action":"log_completed","text":false}`, "invalid Jobs system arguments"},
		{`{"action":"spec_submit","title":"strict","tasks":[{"key":"task","standing_agent_id":"agent","instructions":"do","depends_on":[]}],"run_id":"not-used"}`, "field is not valid for spec_submit"},
	} {
		if _, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(tc.raw)}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("handler error=%v, want %q for %s", err, tc.want, tc.raw)
		}
	}
}
