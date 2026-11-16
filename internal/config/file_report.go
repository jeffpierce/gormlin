package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FileIssue explains a skipped file key or a file-level effect that needs
// attention. Detail is operator-facing and never contains a setting's value.
type FileIssue struct {
	Key    string `json:"key"`
	Cause  string `json:"cause"`
	Detail string `json:"detail"`
}

// FileReport is the operator-facing reading of one gormlin.json occurrence.
type FileReport struct {
	Path   string
	Absent bool
	// Invalid is set when the whole file cannot be used; nothing in it applies.
	Invalid *FileIssue
	// Keys are individual keys skipped while reading the file.
	Keys []FileIssue
}

// Keys whose values may carry credentials or environment: a decode error is
// described by shape only, never by the decoder's text.
var sensitiveFileKeys = map[string]bool{
	"providers": true, "mcpServers": true, "billingSources": true, "providerOrigin": true,
	"browserHomepage": true, "editorArguments": true, "memoryEmbeddingOllamaURL": true, "personName": true,
}

// ReadBootstrapFileReport reads gormlin.json once and returns the input
// the watched-file reader applies, plus an explanation of everything it skipped, so
// the explanation always describes exactly the bytes being applied.
func ReadBootstrapFileReport(dataRoot string) (seam.ConfigFileInput, FileReport, error) {
	path := filepath.Join(dataRoot, "gormlin.json")
	report := FileReport{Path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		report.Absent = true
		return seam.ConfigFileInput{Digest: "absent"}, report, nil
	}
	if err != nil {
		return seam.ConfigFileInput{}, report, fmt.Errorf("config: read %s: %w", path, err)
	}
	file := decodeFileConfig(data)
	input := seam.ConfigFileInput{Digest: digestBytes(data), Fields: cloneFileValues(file.inputFields)}
	report.Invalid, report.Keys = describeFileProblems(data)
	return input, report, nil
}

func describeFileProblems(data []byte) (*FileIssue, []FileIssue) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return &FileIssue{Cause: "invalid_json", Detail: jsonProblem(data, err)}, nil
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	conflicts := fileConfigAliasConflicts(names)
	reportedConflicts := map[string]bool{}
	var issues []FileIssue
	for _, name := range names {
		canonical := canonicalFileKey(name)
		if conflicts[canonical] {
			if !reportedConflicts[canonical] {
				issues = append(issues, FileIssue{Key: canonical, Cause: "alias_conflict",
					Detail: "multiple spellings name the same setting; keep only one spelling"})
				reportedConflicts[canonical] = true
			}
			continue
		}
		if canonical == "" {
			issues = append(issues, FileIssue{Key: safeFieldName(name), Cause: "unknown_key", Detail: unknownKeyDetail(name)})
			continue
		}
		if fileJSONValueIsNull(values[name]) {
			issues = append(issues, FileIssue{Key: canonical, Cause: "null_not_supported", Detail: nullFileValueDetail(canonical)})
			continue
		}
		var one fileConfig
		keyJSON, _ := json.Marshal(name)
		body := append(append(append([]byte{'{'}, keyJSON...), ':'), append(values[name], '}')...)
		if err := json.Unmarshal(body, &one); err != nil {
			issues = append(issues, FileIssue{Key: canonical, Cause: "invalid_value", Detail: valueProblem(canonical, err)})
		}
	}
	return nil, issues
}

func jsonProblem(data []byte, err error) string {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		line, column := lineColumn(data, syntax.Offset)
		return fmt.Sprintf("gormlin.json is not valid JSON at line %d, column %d", line, column)
	}
	return "gormlin.json must hold one JSON object ({ \"key\": value, ... }) at the top level"
}

func lineColumn(data []byte, offset int64) (int, int) {
	if offset > int64(len(data)) {
		offset = int64(len(data))
	}
	line, column := 1, 1
	for _, b := range data[:offset] {
		if b == '\n' {
			line, column = line+1, 1
			continue
		}
		column++
	}
	return line, column
}

func valueProblem(key string, err error) string {
	var typed *json.UnmarshalTypeError
	if errors.As(err, &typed) && typed.Type != nil {
		return fmt.Sprintf("%s needs %s, but the file has a JSON %s", key, jsonShape(typed.Type), typed.Value)
	}
	if sensitiveFileKeys[key] {
		return key + " could not be read; check its structure against the settings reference"
	}
	return boundIssueText(key+" could not be read: "+err.Error(), 240)
}

func jsonShape(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Slice, reflect.Array:
		return "a list"
	default:
		return "an object"
	}
}

func unknownKeyDetail(name string) string {
	quoted := safeFieldName(name)
	if suggestion := closestFileKey(name); suggestion != "" {
		return fmt.Sprintf("%q is not a gormlin.json setting; did you mean %q?", quoted, suggestion)
	}
	return fmt.Sprintf("%q is not a gormlin.json setting", quoted)
}

func closestFileKey(name string) string {
	normal := func(value string) string { return strings.ToLower(strings.ReplaceAll(value, "_", "")) }
	want := normal(name)
	best, bestDistance := "", 0
	for _, field := range fileConfigFields {
		candidate := field.canonical
		distance := editDistance(want, normal(candidate))
		if best == "" || distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	limit := len(want) / 3
	if limit < 2 {
		limit = 2
	}
	if bestDistance > limit {
		return ""
	}
	return best
}

func editDistance(a, b string) int {
	previous := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		current := make([]int, len(b)+1)
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous = current
	}
	return previous[len(b)]
}

func boundIssueText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return value
}
