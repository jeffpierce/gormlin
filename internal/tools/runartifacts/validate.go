package runartifacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const expectedShape = `Expected {"action":"publish","run_id":"<run id>","intent":"<why>","files":[{"path":"...","location_intent":"workspace|outside"}] and/or "commits" and/or "resources"}.`

type publishRequest struct {
	Action string `json:"action"`
	seam.RunArtifactPublishCommand
}

// decodePublishRequest parses and validates a run_artifacts call. On failure
// the returned message names every field that is missing or invalid plus the
// expected shape; it carries field names only, never argument values.
func decodePublishRequest(arguments []byte) (publishRequest, string) {
	var request publishRequest
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, "Malformed run artifact publication request: " + decodeCause(err) + " " + expectedShape
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return request, "Malformed run artifact publication request: extra data after the JSON object. " + expectedShape
	}
	var problems []string
	if request.Action != "publish" {
		problems = append(problems, `"action" must be "publish"`)
	}
	if request.RunID == "" {
		problems = append(problems, `"run_id" is missing or empty`)
	}
	if request.Intent == "" {
		problems = append(problems, `"intent" is missing or empty`)
	}
	if len(request.Files)+len(request.Commits)+len(request.Resources) == 0 {
		problems = append(problems, `at least one of "files", "commits" or "resources" is required`)
	}
	if len(problems) == 0 {
		return request, ""
	}
	return request, "Malformed run artifact publication request: " + strings.Join(problems, "; ") + ". " + expectedShape
}

func decodeCause(err error) string {
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	switch {
	case errors.As(err, &typeErr):
		return `field "` + typeErr.Field + `" must be a JSON ` + typeErr.Type.String() + "."
	case errors.As(err, &syntaxErr):
		return "the arguments are not valid JSON."
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return "unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field ") + "."
	default:
		return "the arguments could not be read as a JSON object."
	}
}
