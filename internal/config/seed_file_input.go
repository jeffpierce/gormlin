package config

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadBootstrapFile is shared by boot seeding and the live file watcher.
func ReadBootstrapFile(dataRoot string) (seam.ConfigFileInput, []string, error) {
	file, _, err := readFileConfig(dataRoot)
	if err != nil {
		return seam.ConfigFileInput{}, nil, err
	}
	return seam.ConfigFileInput{Digest: file.inputDigest, Fields: cloneFileValues(file.inputFields)}, append([]string(nil), file.issues...), nil
}

func decodeFileConfig(data []byte) fileConfig {
	file := fileConfig{keyDigests: map[string]string{}}
	var values map[string]json.RawMessage
	if json.Unmarshal(data, &values) != nil || values == nil {
		file.issues = []string{"file"}
		return file
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		var one fileConfig
		keyJSON, _ := json.Marshal(key)
		if err := json.Unmarshal(append(append(append([]byte{'{'}, keyJSON...), ':'), append(values[key], '}')...), &one); err != nil {
			file.issues = append(file.issues, safeFieldName(key))
			continue
		}
		canonical := canonicalFileKey(key)
		if canonical == "" {
			file.issues = append(file.issues, safeFieldName(key))
			continue
		}
		mergeFileConfig(&file, one)
		var semantic any
		if json.Unmarshal(values[key], &semantic) != nil {
			file.issues = append(file.issues, canonical)
			continue
		}
		raw, err := json.Marshal(semantic)
		if err != nil {
			file.issues = append(file.issues, canonical)
			continue
		}
		hash := digestBytes(raw)
		file.keyDigests[canonical] = hash
		file.inputFields = append(file.inputFields, seam.ConfigFileValue{Key: canonical, Value: raw, Hash: hash})
	}
	return file
}

func mergeFileConfig(dst *fileConfig, src fileConfig) {
	d, s := reflect.ValueOf(dst).Elem(), reflect.ValueOf(src)
	for i := 0; i < s.NumField(); i++ {
		field := d.Type().Field(i)
		if field.Name == "inputDigest" || field.Name == "keyDigests" || field.Name == "inputFields" || field.Name == "issues" {
			continue
		}
		df, sf := d.Field(i), s.Field(i)
		if field.Anonymous {
			mergeFileStruct(df, sf)
			continue
		}
		if sf.Kind() == reflect.Pointer && !sf.IsNil() {
			df.Set(sf)
		}
	}
}

func mergeFileStruct(dst, src reflect.Value) {
	for i := 0; i < src.NumField(); i++ {
		sf := src.Field(i)
		if sf.Kind() == reflect.Pointer && !sf.IsNil() {
			dst.Field(i).Set(sf)
		}
	}
}

// fileConfigKeys is the one list of keys gormlin.json accepts; matching
// ignores case and underscores. file_report.go suggests from it.
var fileConfigKeys = []string{"dataRoot", "debug", "debugModules", "skills.dirs", "shellUDF", "codexHome", "claudeCredentialsPath", "browserHomepage", "loggingLevel", "sessionMode", "onboarding", "pageAccessibilityPolicy", "maxTokens", "thinkingLevel", "temperature", "editorExecutable", "editorArguments", "memoryDatabaseDirectory", "memoryDefaultDatabase", "memoryEmbeddingOllamaURL", "memoryEmbeddingModel", "memoryEmbeddingKeepAlive", "memoryEmbeddingTimeout", "composer", "showThinkingByDefault", "browserSidebarCollapsedByDefault", "tools", "contextCompaction", "defaultPermissionTier", "conversationPermissionTiers", "palaceToolFace", "palaceToolFaces", "palaceSimilarity", "palaceProfiles", "requestLimits", "timeLimits", "providerOrigin", "providers", "standingAgentRevisions", "mcpServers", "billingSources"}

func canonicalFileKey(name string) string {
	key := strings.ToLower(strings.ReplaceAll(name, "_", ""))
	for _, candidate := range fileConfigKeys {
		if key == strings.ToLower(strings.ReplaceAll(candidate, "_", "")) {
			return candidate
		}
	}
	return ""
}

func safeFieldName(name string) string {
	if name == "" {
		return "empty_field_name"
	}
	if strings.ContainsAny(name, "\r\n\x00") {
		return "field_name_with_control_characters"
	}
	if len(name) > 64 {
		return strings.ToValidUTF8(name[:64], "")
	}
	return name
}

func cloneFileLayer(source map[string]string) map[string]string {
	if source == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func cloneFileValues(source []seam.ConfigFileValue) []seam.ConfigFileValue {
	out := append([]seam.ConfigFileValue(nil), source...)
	for i := range out {
		out[i].Value = append([]byte(nil), out[i].Value...)
	}
	return out
}
