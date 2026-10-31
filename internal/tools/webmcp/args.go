package webmcp

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// arguments is the decoded call of any action. Fields an action does not use
// are refused for it, so the model learns the action's real shape.
type arguments struct {
	Action          string                   `json:"action"`
	Tool            string                   `json:"tool"`
	Input           json.RawMessage          `json:"input"`
	ExpectedContext *seam.BrowserReadContext `json:"expected_context"`
	Query           string                   `json:"query"`
	Limit           int                      `json:"limit"`
}

func argumentInvalid(field string) error {
	return &seam.WebMCPError{Code: seam.CodeWebMCPInputInvalid, Cause: seam.WebMCPCauseArgumentInvalid + field}
}

// decodeArgs validates the shape once: a JSON object with known fields, a known
// action and only the fields that action takes.
func decodeArgs(raw json.RawMessage) (arguments, error) {
	var args arguments
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return arguments{}, argumentInvalid("arguments")
	}
	if _, err := dec.Token(); err != io.EOF {
		return arguments{}, argumentInvalid("arguments")
	}
	switch args.Action {
	case "list":
		if args.Tool != "" || args.Input != nil || args.ExpectedContext != nil || args.Query != "" || args.Limit != 0 {
			return arguments{}, argumentInvalid("list_takes_no_arguments")
		}
	case "call":
		if args.Tool == "" {
			return arguments{}, argumentInvalid("tool")
		}
		if args.Query != "" || args.Limit != 0 {
			return arguments{}, argumentInvalid("call_takes_tool_input_expected_context")
		}
		if args.ExpectedContext != nil && !args.ExpectedContext.Valid() {
			return arguments{}, argumentInvalid("expected_context")
		}
	case "sites":
		if args.Tool != "" || args.Input != nil || args.ExpectedContext != nil {
			return arguments{}, argumentInvalid("sites_takes_query_limit")
		}
	default:
		return arguments{}, argumentInvalid("action")
	}
	return args, nil
}
