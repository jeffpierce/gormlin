package main

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolplan "github.com/jeffpierce/gormlin/internal/tools/plan"
)

// transcriptPlanFacts is the plan service's view of conversation transcripts.
type transcriptPlanFacts struct{}

func (transcriptPlanFacts) Append(ctx context.Context, conversationID, name string, value any) error {
	return conversation.AppendOperatorFact(ctx, conversationID, name, value)
}

func (transcriptPlanFacts) Read(ctx context.Context, conversationID, name string, limit int) ([]json.RawMessage, bool, error) {
	return conversation.ReadOperatorFacts(ctx, conversationID, name, limit)
}

// composePlan registers the plan and todo tools and feeds Codex's native plan
// updates into the same todo list.
func composePlan(registry *tools.Registry, authority *config.Authority, log *slog.Logger) *plan.Service {
	service := plan.New(transcriptPlanFacts{}, log)
	watchPlanReturnTier(authority, service, log)
	toolplan.Register(registry, service)
	codex.SetTodoObserver(func(ctx context.Context, conversationID string, items []codex.TodoItem) error {
		todo := make([]plan.TodoItem, len(items))
		for i, item := range items {
			todo[i] = plan.TodoItem{Text: item.Text, Status: seam.PlanTodoStatus(item.Status)}
		}
		return service.SetTodo(ctx, conversationID, "codex_native", todo)
	})
	return service
}
