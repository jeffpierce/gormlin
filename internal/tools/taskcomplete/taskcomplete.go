// Package taskcomplete is the tool a Jobs worker finishes its task with.
package taskcomplete

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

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
		var args struct {
			Report string `json:"report"`
		}
		if err := json.NewDecoder(bytes.NewReader(call.Arguments)).Decode(&args); err != nil {
			return tools.ToolResult{}, errors.New("task_complete takes one argument, report (text): " + err.Error())
		}
		e := tools.ExecutionContextFrom(ctx)
		actor := seam.LiveControlActor{OperationID: e.OperationID, ToolCallID: call.ID, StandingAgentID: e.StandingAgentID, ConfigRevision: e.ConfigRevision}
		if e.AcceptedOrigin != nil { // CompleteTask answers a caller that has no task
			actor.Origin = *e.AcceptedOrigin
			if actor.Origin.Work != nil {
				actor.PrincipalID = actor.Origin.Work.Producer.PrincipalID
			}
		}
		saved, err := tasks.CompleteTask(ctx, actor, args.Report)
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
