package main

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolaskuser "github.com/jeffpierce/gormlin/internal/tools/askuser"
)

// One authority serves the parked tool call and the operator's bridge view.
func composeAskUser(registry *tools.Registry) (*askuser.Service, seam.SecretInputHandler) {
	service := askuser.New()
	registry.RegisterOperatorWait(toolaskuser.Definition(), toolaskuser.Handler(service))
	return service, func(ctx context.Context, callID string, question seam.SecretInputQuestion) (seam.SecretInputAnswer, error) {
		execution := tools.ExecutionContextFrom(ctx)
		if execution.AcceptedOrigin == nil || execution.AcceptedOrigin.Endpoint.PrincipalID == "" {
			return seam.SecretInputAnswer{}, errors.New("secure input has no accepted operator identity")
		}
		options := make([]askuser.Option, len(question.Options))
		for i, option := range question.Options {
			options[i] = askuser.Option{Label: option.Label, Description: option.Description}
		}
		reply, err := service.WaitSecret(ctx, askuser.Identity{
			PrincipalID:    execution.AcceptedOrigin.Endpoint.PrincipalID,
			ConversationID: execution.AcceptedOrigin.ConversationID,
			OperationID:    execution.OperationID, ToolCallID: callID,
		}, askuser.Request{Question: question.Question, Options: options, FreeformOnly: len(options) == 0})
		return seam.SecretInputAnswer{Outcome: reply.Outcome, Labels: reply.Labels, Text: reply.Text}, err
	}
}
