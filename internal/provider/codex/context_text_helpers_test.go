package codex

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// buildContextInputs is the test view of the dispatch projection with no
// import budget and the transport frame limit. Production calls
// buildBoundedContextInputs directly.
func buildContextInputs(history seam.Transcript, current seam.Content, importHistory bool) ([]appserver.UserInput, error) {
	inputs, _, err := buildBoundedContextInputs(context.Background(), history, current, importHistory, newImportBudget(0, ""), appserver.MaxRequestParamsBytes)
	return inputs, err
}

// buildContextInput is the text-only view the context tests assert against.
func buildContextInput(history seam.Transcript, current seam.Content, importHistory bool) (string, error) {
	inputs, err := buildContextInputs(history, current, importHistory)
	if err != nil {
		return "", err
	}
	if len(inputs) != 1 || inputs[0].Type != "text" {
		return "", fmt.Errorf("codex context: native image inputs require typed app-server input")
	}
	return inputs[0].Text, nil
}
