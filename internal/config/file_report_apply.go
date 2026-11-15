package config

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FileApplyPreview is what applying one file occurrence over current would
// do, computed without writing: the keys whose value changed and would land,
// and the changed keys the apply would skip with their reasons.
type FileApplyPreview struct {
	Changed []string
	Skipped []FileIssue
}

// PreviewBootstrapFileInput runs the same key-by-key layering the authority
// runs for a live file edit (applyBootstrapFileInput on a clone) and names
// every key it would skip. The watcher reports this beside the receipt, so a
// skipped key is never presented as applied.
func PreviewBootstrapFileInput(current Config, input *seam.ConfigFileInput) FileApplyPreview {
	var preview FileApplyPreview
	if input == nil {
		return preview
	}
	prior := current.BootstrapFileLayer
	for _, field := range input.Fields {
		if field.Key != "" && field.Hash != "" && prior[field.Key] != field.Hash {
			preview.Changed = append(preview.Changed, field.Key)
		}
	}
	_, issues, _, err := applyBootstrapFileInput(current, input, false)
	if err != nil {
		preview.Skipped = append(preview.Skipped, FileIssue{Cause: "file_unusable", Detail: typedMessage(err, "the file could not be layered over the current settings")})
		return preview
	}
	for _, issue := range issues {
		detail := ""
		switch issue.Cause {
		case "invalid_or_cross_field_file_value":
			detail = fieldValidationDetail(current, input, issue.Field)
		case "location_change_requires_bootstrap_relocation":
			detail = issue.Field + " is read only when a profile starts; move a profile with --adopt-profile-from instead of editing it live"
		case "superseded_by_palace_tool_faces":
			detail = "palaceToolFace is retired; this file's palaceToolFaces list is used instead"
		case "palace_tool_faces_already_stored":
			detail = "palaceToolFace is retired; the stored palaceToolFaces list is kept"
		case "legacy_file_provenance_unknown":
			detail = "This unchanged file has no per-key history. Gormlin kept the saved value. To resolve safely, temporarily remove the file keys and save, then add back only the keys the file should override."
		case "null_not_supported":
			detail = nullFileValueDetail(issue.Field)
		default:
			detail = issue.Field + " could not be read"
		}
		// Issues may spell a key the way the file did (palace_tool_face);
		// Changed uses the canonical spelling, so skipped keys must too or a
		// skipped key would be reported as applied.
		key := issue.Field
		if canonical := canonicalFileKey(key); canonical != "" {
			key = canonical
		}
		preview.Skipped = append(preview.Skipped, FileIssue{Key: key, Cause: issue.Cause, Detail: detail})
	}
	return preview
}

// fieldValidationDetail re-runs one rejected key alone to recover the
// validator's operator-facing message (the same text Admin shows when it
// rejects that value).
func fieldValidationDetail(current Config, input *seam.ConfigFileInput, key string) string {
	for _, field := range input.Fields {
		if safeFieldName(field.Key) != key {
			continue
		}
		candidate, _, err := applyOneFileValue(cloneConfig(current), field)
		if err == nil {
			_, err = validateSnapshot(candidate)
		}
		if err == nil {
			return key + " depends on another setting in this file that was not applied"
		}
		// Only the validator's typed operator message is shown (never a raw
		// decoder error), so a credential-bearing key cannot echo its value.
		return key + " was rejected: " + typedMessage(err, "the value is not valid")
	}
	return key + " was rejected"
}

func typedMessage(err error, fallback string) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Message != "" {
		return boundIssueText(typed.Message, 240)
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.Message != "" {
		return boundIssueText(pointer.Message, 240)
	}
	return fallback
}
