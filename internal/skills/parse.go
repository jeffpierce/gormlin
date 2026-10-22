package skills

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var utf8BOM = []byte{0xef, 0xbb, 0xbf}

func parseSkill(path, directory string, raw []byte) (Skill, []Diagnostic, bool) {
	diagnostics := []Diagnostic{}
	if !utf8.Valid(raw) {
		return Skill{}, []Diagnostic{{Path: path, Code: "skill_invalid_utf8", Cause: "SKILL.md is not valid UTF-8."}}, false
	}
	frontmatter, body, code := splitFrontmatter(raw)
	if code != "" {
		cause := "SKILL.md must begin with YAML frontmatter delimited by --- lines."
		if code == "frontmatter_unclosed" {
			cause = "SKILL.md frontmatter has no closing --- delimiter."
		}
		return Skill{}, []Diagnostic{{Path: path, Code: code, Cause: cause}}, false
	}
	var fields map[string]any
	if err := yaml.Unmarshal(frontmatter, &fields); err != nil {
		return Skill{}, []Diagnostic{{Path: path, Code: "frontmatter_invalid_yaml", Cause: "SKILL.md frontmatter YAML could not be parsed."}}, false
	}
	if fields == nil {
		fields = map[string]any{}
	}
	name, hasName := fields["name"].(string)
	description, hasDescription := fields["description"].(string)
	if !hasName || strings.TrimSpace(name) == "" {
		diagnostics = append(diagnostics, Diagnostic{Path: path, Code: "required_field_missing", Cause: "Required frontmatter field name is missing or empty."})
	}
	if !hasDescription || strings.TrimSpace(description) == "" {
		diagnostics = append(diagnostics, Diagnostic{Path: path, Code: "required_field_missing", Cause: "Required frontmatter field description is missing or empty."})
	}
	if len(diagnostics) > 0 {
		return Skill{}, diagnostics, false
	}
	license, optionalDiagnostics := optionalString(fields, "license", path)
	diagnostics = append(diagnostics, optionalDiagnostics...)
	compatibility, optionalDiagnostics := optionalString(fields, "compatibility", path)
	diagnostics = append(diagnostics, optionalDiagnostics...)
	allowedTools, optionalDiagnostics := optionalString(fields, "allowed-tools", path)
	diagnostics = append(diagnostics, optionalDiagnostics...)
	metadata, metadataDiagnostics := parseMetadata(fields["metadata"], path)
	diagnostics = append(diagnostics, metadataDiagnostics...)

	skill := Skill{
		Name: name, Description: description, License: license, Compatibility: compatibility,
		AllowedTools: allowedTools, Metadata: metadata, Path: path, Directory: directory,
		SHA256: hashBytes(raw), FullText: string(raw), Body: string(body),
	}
	diagnostics = append(diagnostics, validateSkill(skill)...)
	return skill, diagnostics, true
}

func splitFrontmatter(raw []byte) ([]byte, []byte, string) {
	start := 0
	if bytes.HasPrefix(raw, utf8BOM) {
		start = len(utf8BOM)
	}
	opening, position, _ := nextLine(raw, start)
	if strings.TrimSpace(string(opening)) != "---" {
		return nil, nil, "frontmatter_missing"
	}
	yamlStart := position
	for position <= len(raw) {
		lineStart := position
		line, next, hadNewline := nextLine(raw, position)
		if strings.TrimSpace(string(line)) == "---" {
			return raw[yamlStart:lineStart], raw[next:], ""
		}
		if !hadNewline {
			break
		}
		position = next
	}
	return nil, nil, "frontmatter_unclosed"
}

func nextLine(data []byte, start int) ([]byte, int, bool) {
	if start >= len(data) {
		return nil, len(data), false
	}
	index := bytes.IndexByte(data[start:], '\n')
	if index < 0 {
		line := data[start:]
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		return line, len(data), false
	}
	end := start + index
	line := data[start:end]
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	return line, end + 1, true
}

func optionalString(fields map[string]any, key, path string) (string, []Diagnostic) {
	value, exists := fields[key]
	if !exists || value == nil {
		return "", nil
	}
	result, ok := value.(string)
	if !ok {
		return "", []Diagnostic{{Path: path, Code: "optional_field_invalid", Cause: "Optional frontmatter field " + key + " is not a string and was ignored."}}
	}
	return result, nil
}

func parseMetadata(value any, path string) (map[string]string, []Diagnostic) {
	if value == nil {
		return nil, nil
	}
	fields, ok := value.(map[string]any)
	if !ok {
		return nil, []Diagnostic{{Path: path, Code: "metadata_invalid", Cause: "Frontmatter metadata is not a string map and was ignored."}}
	}
	metadata := make(map[string]string, len(fields))
	diagnostics := []Diagnostic{}
	for key, value := range fields {
		text, ok := value.(string)
		if !ok {
			diagnostics = append(diagnostics, Diagnostic{Path: path, Code: "metadata_value_invalid", Cause: "A metadata entry is not a string and was ignored."})
			continue
		}
		metadata[key] = text
	}
	return metadata, diagnostics
}

func validateSkill(skill Skill) []Diagnostic {
	diagnostics := []Diagnostic{}
	if skill.Name != strings.TrimSpace(skill.Name) || utf8.RuneCountInString(skill.Name) > 64 || !validSkillName(skill.Name) {
		diagnostics = append(diagnostics, Diagnostic{Path: skill.Path, Code: "name_convention", Cause: "Skill name does not follow the recommended lowercase name convention; loaded anyway."})
	}
	if utf8.RuneCountInString(skill.Description) > 1024 {
		diagnostics = append(diagnostics, Diagnostic{Path: skill.Path, Code: "description_length", Cause: "Skill description exceeds the recommended 1024 characters; loaded anyway."})
	}
	if utf8.RuneCountInString(skill.Compatibility) > 500 {
		diagnostics = append(diagnostics, Diagnostic{Path: skill.Path, Code: "compatibility_length", Cause: "Skill compatibility exceeds the recommended 500 characters; loaded anyway."})
	}
	if base := lastPathComponent(skill.Directory); skill.Name != base {
		diagnostics = append(diagnostics, Diagnostic{Path: skill.Path, Code: "name_parent_mismatch", Cause: "Skill name differs from its parent directory; loaded anyway."})
	}
	return diagnostics
}

func validSkillName(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") || strings.Contains(name, "--") {
		return false
	}
	for _, r := range name {
		if r != '-' && !unicode.IsLower(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func lastPathComponent(path string) string { return filepath.Base(path) }

func hashBytes(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}
