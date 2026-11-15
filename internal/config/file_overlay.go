package config

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fileInputIssue struct {
	Field string
	Cause string
}

// applyBootstrapFileInput layers one watched or seeded file over base, key by key.
// allowLocations is true only for the first seed (seed.go), whose base is the
// unstored default; live edits pass false.
func applyBootstrapFileInput(base Config, input *seam.ConfigFileInput, allowLocations bool) (Config, []fileInputIssue, map[string]string, error) {
	if input == nil {
		return base, nil, nil, nil
	}
	if input.Digest == "" {
		return Config{}, nil, nil, configError(seam.CodeConfigInvalid, "file_digest_missing", "The watched configuration file digest is unavailable.")
	}
	current := cloneConfig(base)
	from := map[string]string{}
	priorLayer := cloneFileLayer(current.BootstrapFileLayer)
	fields := append([]seam.ConfigFileValue(nil), input.Fields...)
	issues := []fileInputIssue{}
	keptFields := fields[:0]
	for _, field := range fields {
		canonical := canonicalFileKey(field.Key)
		if canonical != "" && field.Hash != "" && fileJSONValueIsNull(field.Value) {
			issues = append(issues, fileInputIssue{Field: canonical, Cause: "null_not_supported"})
			continue
		}
		keptFields = append(keptFields, field)
	}
	fields = keptFields
	// A legacy whole-file digest with no per-key history cannot tell whether a
	// same-digest key was applied or later changed in Admin. Preserve the live
	// value and report the ambiguity rather than treating the key as a baseline.
	legacyLayerUnknown := len(priorLayer) == 0 && current.BootstrapFileDigest == input.Digest
	if legacyLayerUnknown {
		for _, field := range fields {
			if field.Key == "" || field.Hash == "" {
				issues = append(issues, fileInputIssue{Field: safeFieldName(field.Key), Cause: "invalid_file_value"})
				continue
			}
			issues = append(issues, fileInputIssue{Field: field.Key, Cause: "legacy_file_provenance_unknown"})
		}
	}
	// A file that names the list makes the retired single object redundant: the
	// legacy key is skipped whether or not it changed (see legacyFaceSkipCause).
	listNamed := false
	for _, field := range fields {
		if field.Key == canonicalFaceListKey {
			listNamed = true
		}
	}
	changed := make([]seam.ConfigFileValue, 0, len(fields))
	for _, field := range fields {
		if legacyLayerUnknown {
			break
		}
		if field.Key == "" || field.Hash == "" {
			issues = append(issues, fileInputIssue{Field: safeFieldName(field.Key), Cause: "invalid_file_value"})
			continue
		}
		if field.Key == canonicalLegacyFaceKey && priorLayer[field.Key] != field.Hash {
			if cause := legacyFaceSkipCause(listNamed, allowLocations); cause != "" {
				issues = append(issues, fileInputIssue{Field: "palace_tool_face", Cause: cause})
				continue
			}
		}
		if !allowLocations && isLocationKey(field.Key) && priorLayer[field.Key] != field.Hash {
			issues = append(issues, fileInputIssue{Field: field.Key, Cause: "location_change_requires_bootstrap_relocation"})
			continue
		}
		if priorLayer[field.Key] != field.Hash {
			changed = append(changed, field)
		}
	}
	// Revisit dependent keys after a valid sibling lands (for example providers
	// supplies the graph needed for provider_origin's validation).
	for len(changed) > 0 {
		progress := false
		next := make([]seam.ConfigFileValue, 0, len(changed))
		for _, field := range changed {
			candidate, source, err := applyOneFileValue(current, field)
			if err == nil {
				candidate, err = validateSnapshot(candidate)
			}
			if err != nil {
				next = append(next, field)
				continue
			}
			current = candidate
			for key, value := range source {
				from[key] = value
			}
			progress = true
		}
		changed = next
		if !progress {
			break
		}
	}
	for _, field := range changed {
		issues = append(issues, fileInputIssue{Field: safeFieldName(field.Key), Cause: "invalid_or_cross_field_file_value"})
	}
	if !legacyLayerUnknown {
		// A read-only file edit cannot erase current values. The key layer records
		// the latest file state, so unchanged keys never reassert an older value.
		nextLayer := make(map[string]string, len(fields))
		for _, field := range fields {
			if field.Key != "" && field.Hash != "" {
				nextLayer[field.Key] = field.Hash
			}
		}
		current.BootstrapFileLayer = nextLayer
	}
	current.BootstrapFileDigest = input.Digest
	return current, issues, from, nil
}

// BootstrapFileInputNeedsApply reports whether the current recognized file
// fields differ from the durable per-key layer. A same-digest file can still
// need application when a newer reader recognizes a key that the old layer
// could not record.
func BootstrapFileInputNeedsApply(current Config, input *seam.ConfigFileInput) bool {
	if input == nil {
		return false
	}
	if current.BootstrapFileDigest != input.Digest {
		return true
	}
	if len(current.BootstrapFileLayer) == 0 {
		return len(input.Fields) > 0
	}
	for _, field := range input.Fields {
		if field.Key != "" && field.Hash != "" && current.BootstrapFileLayer[field.Key] != field.Hash {
			return true
		}
	}
	return false
}

func isLocationKey(key string) bool {
	return strings.EqualFold(key, "DataRoot")
}

func applyOneFileValue(base Config, field seam.ConfigFileValue) (Config, map[string]string, error) {
	var single fileConfig
	key, _ := json.Marshal(field.Key)
	body := append([]byte{'{'}, key...)
	body = append(body, ':')
	body = append(body, field.Value...)
	body = append(body, '}')
	if err := json.Unmarshal(body, &single); err != nil {
		return Config{}, nil, err
	}
	from := map[string]string{}
	if err := applyFileConfig(&base, from, single); err != nil {
		return Config{}, nil, err
	}
	return base, from, nil
}
