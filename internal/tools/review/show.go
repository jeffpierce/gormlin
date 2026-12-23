package review

import (
	"context"
	"encoding/json"

	changes "github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type Shower interface {
	Show(ctx context.Context, workspace string, agent seam.OpaqueID, request changes.ShowRequest) (seam.ReviewProposal, error)
}

func ShowDefinition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: "review_range", Description: "Show the person the difference between two commits of your workspace's repository: it opens in the What changes pane on their screen, for reading only. Use it when they ask to see a diff. Give a short intent (the heading), from_commit and to_commit. It works for any number of files and changes nothing.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["show"]},"intent":{"type":"string","minLength":1},"from_commit":{"type":"string","minLength":1},"to_commit":{"type":"string","minLength":1}},"required":["action","intent","from_commit","to_commit"],"additionalProperties":false}`)}
}

func ShowHandler(shower Shower, root workspace.Root) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var request changes.ShowRequest
		if err := json.Unmarshal(call.Arguments, &request); err != nil {
			return tools.ToolResult{}, err
		}
		place, err := callWorkspace(ctx, root)
		if err != nil {
			return tools.ToolResult{}, err
		}
		view, err := shower.Show(ctx, place.Path, tools.ExecutionContextFrom(ctx).StandingAgentID, request)
		if err != nil {
			return tools.ToolResult{}, err
		}
		added, removed := 0, 0
		for _, file := range view.Files {
			added, removed = added+file.Added, removed+file.Removed
		}
		encoded, err := json.Marshal(map[string]any{"state": "shown", "files": len(view.Files), "added": added, "removed": removed,
			"from_commit": view.BaseCommit, "to_commit": view.HeadCommit})
		return tools.TextResult(string(encoded)), err
	}
}
