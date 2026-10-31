package webmcp

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Causes of a body the host refuses to apply. Fixed strings: a refused body is
// page text and none of it is quoted.
var (
	errToolName       = errors.New("tool_name_invalid")
	errToolTitle      = errors.New("tool_title_invalid")
	errToolDesc       = errors.New("tool_description_invalid")
	errToolSchema     = errors.New("tool_schema_invalid")
	errToolKind       = errors.New("tool_kind_invalid")
	errToolFields     = errors.New("tool_fields_invalid")
	errToolExposed    = errors.New("tool_exposed_to_invalid")
	errToolDuplicate  = errors.New("tool_name_duplicate")
	errToolsTooMany   = errors.New("tools_too_many")
	errSeqInvalid     = errors.New("seq_invalid")
	errRejectedFields = errors.New("rejected_fields_invalid")
)

// validateTool checks one page-authored tool against the seam bounds.
func validateTool(t seam.WebMCPPageTool) error {
	if n := units(t.Name); n < 1 || n > seam.WebMCPMaxToolNameUnits || hasControl(t.Name) {
		return errToolName
	}
	if units(t.Title) > seam.WebMCPMaxToolTitleUnits {
		return errToolTitle
	}
	if n := units(t.Description); n < 1 || n > seam.WebMCPMaxToolDescriptionUnits {
		return errToolDesc
	}
	if err := validateSchema(t.InputSchema); err != nil {
		return err
	}
	switch t.Kind {
	case seam.WebMCPToolImperative:
		if t.Autosubmit {
			return errToolFields
		}
	case seam.WebMCPToolDeclarative:
		if len(t.ExposedTo) > 0 {
			return errToolFields
		}
	default:
		return errToolKind
	}
	if len(t.ExposedTo) > seam.WebMCPMaxExposedTo {
		return errToolExposed
	}
	for _, entry := range t.ExposedTo {
		if units(entry) > seam.WebMCPMaxExposedToUnits {
			return errToolExposed
		}
	}
	return nil
}

// validateSchema: a JSON object of at most 32 Ki units.
func validateSchema(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' || units(string(trimmed)) > seam.WebMCPMaxInputSchemaUnits {
		return errToolSchema
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return errToolSchema
	}
	return nil
}

// validateSnapshot checks a whole tools body and returns the records with
// their digests.
func validateSnapshot(body seam.WebMCPPageTools) ([]toolRec, error) {
	if body.Seq < 1 {
		return nil, errSeqInvalid
	}
	if len(body.Tools) > seam.WebMCPMaxToolsPerDocument {
		return nil, errToolsTooMany
	}
	recs := make([]toolRec, 0, len(body.Tools))
	seen := make(map[string]struct{}, len(body.Tools))
	for _, tool := range body.Tools {
		if err := validateTool(tool); err != nil {
			return nil, err
		}
		if _, dup := seen[tool.Name]; dup {
			return nil, errToolDuplicate
		}
		seen[tool.Name] = struct{}{}
		digest, err := ToolDigest(tool)
		if err != nil {
			return nil, errToolSchema
		}
		recs = append(recs, toolRec{tool: tool, digest: digest})
	}
	return recs, nil
}

var rejectCauses = map[string]struct{}{
	seam.WebMCPRejectNameInvalid: {}, seam.WebMCPRejectNameDuplicate: {}, seam.WebMCPRejectDescriptionInvalid: {},
	seam.WebMCPRejectTitleTooLong: {}, seam.WebMCPRejectSchemaInvalid: {}, seam.WebMCPRejectSchemaTooLarge: {},
	seam.WebMCPRejectExecuteMissing: {}, seam.WebMCPRejectExposedToInvalid: {}, seam.WebMCPRejectToolsFull: {},
	seam.WebMCPRejectPropertiesFull: {}, seam.WebMCPRejectSnapshotFull: {},
}

func validateRejected(body seam.WebMCPPageRejected) error {
	if _, known := rejectCauses[body.Cause]; !known {
		return errRejectedFields
	}
	if body.Kind != seam.WebMCPToolImperative && body.Kind != seam.WebMCPToolDeclarative {
		return errRejectedFields
	}
	if units(body.Name) > seam.WebMCPMaxToolNameUnits {
		return errRejectedFields
	}
	return nil
}
