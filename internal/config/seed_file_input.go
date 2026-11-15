package config

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func decodeFileConfig(data []byte) fileConfig {
	file := fileConfig{keyDigests: map[string]string{}}
	var values map[string]json.RawMessage
	if json.Unmarshal(data, &values) != nil || values == nil {
		file.issues = []fileInputIssue{{Field: "file", Cause: "invalid_json"}}
		return file
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	conflicts := fileConfigAliasConflicts(keys)
	reportedConflicts := map[string]bool{}
	for _, key := range keys {
		canonical := canonicalFileKey(key)
		if canonical == "" {
			file.issues = append(file.issues, fileInputIssue{Field: safeFieldName(key), Cause: "unknown_file_key"})
			continue
		}
		if conflicts[canonical] {
			if !reportedConflicts[canonical] {
				file.issues = append(file.issues, fileInputIssue{Field: canonical, Cause: "alias_conflict"})
				reportedConflicts[canonical] = true
			}
			continue
		}
		if fileJSONValueIsNull(values[key]) {
			file.issues = append(file.issues, fileInputIssue{Field: canonical, Cause: "null_not_supported"})
			continue
		}
		var one fileConfig
		keyJSON, _ := json.Marshal(key)
		if err := json.Unmarshal(append(append(append([]byte{'{'}, keyJSON...), ':'), append(values[key], '}')...), &one); err != nil {
			file.issues = append(file.issues, fileInputIssue{Field: canonical, Cause: "invalid_file_value"})
			continue
		}
		mergeFileConfig(&file, one)
		raw, err := canonicalFileJSON(values[key])
		if err != nil {
			file.issues = append(file.issues, fileInputIssue{Field: canonical, Cause: "invalid_file_value"})
			continue
		}
		hash := digestBytes(raw)
		file.keyDigests[canonical] = hash
		file.inputFields = append(file.inputFields, seam.ConfigFileValue{Key: canonical, Value: raw, Hash: hash})
	}
	return file
}

func fileJSONValueIsNull(raw []byte) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func nullFileValueDetail(field string) string {
	return field + " cannot be null; omit the key or provide an explicit value"
}

// canonicalFileJSON sorts object keys on marshal while UseNumber preserves the
// validated numeric token instead of rounding large integers through float64.
func canonicalFileJSON(raw []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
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
