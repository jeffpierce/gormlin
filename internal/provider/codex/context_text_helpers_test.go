package codex

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// buildContextInputs is the test view of the dispatch projection at the
// transport frame limit for a request that is not a prepared new thread.
// Production calls buildBoundedContextInputs directly.
func buildContextInputs(history seam.Transcript, current seam.Content) ([]appserver.UserInput, error) {
	req := seam.DispatchRequest{History: history, Command: seam.SendCommand{Input: current}}
	inputs, _, err := buildBoundedContextInputs(context.Background(), req, appserver.MaxRequestParamsBytes)
	return inputs, err
}

// buildContextInput is the text-only view the context tests assert against.
func buildContextInput(history seam.Transcript, current seam.Content) (string, error) {
	inputs, err := buildContextInputs(history, current)
	if err != nil {
		return "", err
	}
	if len(inputs) != 1 || inputs[0].Type != "text" {
		return "", fmt.Errorf("codex context: native image inputs require typed app-server input")
	}
	return inputs[0].Text, nil
}
