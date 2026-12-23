// Package taskcomplete is the tool a Jobs worker finishes its task with.
package taskcomplete

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: seam.TaskCompleteTool,
		Description: "Finish this Jobs task: call it once everything in your brief is done, with your full report, which the parent and the dependent tasks receive when this turn ends. " +
			"A turn that ends without it leaves the task open and the host starts another turn. Calling it again in the same task replaces the report.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"report":{"type":"string","minLength":1,"description":"What was done, what was checked, and what is left or could not be done."}},"required":["report"],"additionalProperties":false}`)}
}

// Handler marks the accepted caller's own attempt finished. The task is never
// an argument.
func Handler(tasks seam.DAGTaskCompletion) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if tasks == nil {
			return tools.ToolResult{}, errors.New("Jobs system task-completion authority unavailable")
		}
		if len(call.Arguments) > 1<<20 {
			return tools.ToolResult{}, errors.New("task_complete arguments exceed 1 MiB")
		}
		var args struct {
			Report string `json:"report"`
		}
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&args); err != nil {
			return tools.ToolResult{}, errors.New("task_complete takes one argument, report (text): " + err.Error())
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			return tools.ToolResult{}, errors.New("trailing task_complete arguments")
		}
		e := tools.ExecutionContextFrom(ctx)
		if !tools.IsJobsWorker(e.AcceptedOrigin) {
			return tools.ToolResult{}, errors.New("task_complete is only for a worker inside a Jobs task")
		}
		saved, err := tasks.CompleteTask(ctx, seam.LiveControlActor{PrincipalID: e.AcceptedOrigin.Work.Producer.PrincipalID, OperationID: e.OperationID,
			ToolCallID: call.ID, StandingAgentID: e.StandingAgentID, ConfigRevision: e.ConfigRevision, Origin: *e.AcceptedOrigin}, args.Report)
		if err != nil {
			return tools.ToolResult{}, err
		}
		raw, err := json.Marshal(struct {
			Completed   bool   `json:"completed"`
			ReportBytes int    `json:"report_bytes"`
			Next        string `json:"next"`
		}{true, len(saved.Text), "The task ends when this turn ends. End the turn now."})
		if err != nil {
			return tools.ToolResult{}, err
		}
		return tools.TextResult(string(raw)), nil
	}
}
