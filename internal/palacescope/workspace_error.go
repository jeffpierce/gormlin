package palacescope

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// WorkspaceError carries actionable safe diagnostics without echoing YAML
// values or arbitrary file bodies. Unwrap retains the original cause internally.
type WorkspaceError struct {
	Message string
	Cause   error
}

func (e *WorkspaceError) Error() string { return e.Message }
func (e *WorkspaceError) Unwrap() error { return e.Cause }

var yamlLine = regexp.MustCompile(`line [0-9]+`)

func workspaceError(stage string, err error) error {
	message := "workspace .palace.toon " + stage + " failed"
	var pathError *os.PathError
	var typeError *yaml.TypeError
	switch {
	case errors.As(err, &pathError):
		message += ": " + pathError.Err.Error()
	case errors.As(err, &typeError):
		message += ": invalid field or field type; expected profile and six role names as strings"
		if line := yamlLine.FindString(err.Error()); line != "" {
			message += " at " + line
		}
	case stage == "parse":
		message += ": invalid YAML syntax"
		if line := yamlLine.FindString(err.Error()); line != "" {
			message += " at " + line
		}
	default:
		// Validation causes are fixed host strings, never YAML content.
		message = fmt.Sprintf("workspace .palace.toon: %s", strings.TrimPrefix(err.Error(), "workspace .palace.toon "))
	}
	return &WorkspaceError{Message: message, Cause: err}
}
