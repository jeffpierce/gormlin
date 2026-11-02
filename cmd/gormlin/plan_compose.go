package main

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/plan"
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

// composePlan registers the plan tool. The step checklist belongs to the goal
// the operator's approval creates; Codex's native plan updates reach it through
// registerGoalTools.
func composePlan(registry *tools.Registry, authority *config.Authority, log *slog.Logger) *plan.Service {
	service := plan.New(transcriptPlanFacts{}, log)
	watchPlanReturnTier(authority, service, log)
	toolplan.Register(registry, service)
	return service
}
