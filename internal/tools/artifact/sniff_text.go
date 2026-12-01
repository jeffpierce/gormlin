package artifact

import (
	"encoding/json"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

func sniffText(data []byte, name string, ext detected, known bool, familyHint, kindHint, languageHint string) detected {
	sample := data[:min(len(data), 8192)]
	s := strings.TrimSpace(strings.TrimPrefix(string(sample), "\ufeff"))
	lower := strings.ToLower(s)
	// An explicit .txt name is the caller's answer: the markdown and CSV guesses
	// below (a comma and a newline, a leading "- ") must not rename it.
	plainTxt := strings.EqualFold(filepath.Ext(name), ".txt")
	switch {
	case htmlDocument(lower):
		return extensions[".html"]
	case firstElement(lower) == "svg":
		return extensions[".svg"]
	case known && ext.family == "markdown":
		return ext
	case known && ext.family == "mermaid":
		return ext
	case known && ext.family == "html":
		return ext
	case known && ext.family == "svg":
		return ext
	case known && ext.family == "code" && ext.language == "xml":
		return ext
	case json.Valid(data):
		return extensions[".json"]
	case known && ext.family == "spreadsheet" && (ext.extension == ".csv" || ext.extension == ".tsv"):
		return ext
	case strings.HasPrefix(s, "<?xml"):
		return extensions[".xml"]
	case strings.HasPrefix(s, "<"):
		return extensions[".html"]
	case known && ext.family == "code":
		return ext
	case familyHint == "code" || languageHint != "":
		d := detected{"code", "text/plain", ".txt", languageHint}
		if known && ext.family == "code" {
			d = ext
		}
		return d
	case !plainTxt && (strings.HasPrefix(s, "# ") || strings.Contains(s, "\n## ") || strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ")):
		return extensions[".md"]
	case !plainTxt && strings.Contains(s, ",") && strings.Contains(s, "\n"):
		return extensions[".csv"]
	default:
		media, _, err := mime.ParseMediaType(http.DetectContentType(data[:min(len(data), 512)]))
		if err != nil || !strings.HasPrefix(media, "text/") {
			media = "text/plain"
		}
		return detected{"text", media, ".txt", ""}
	}
}

// inheritedName is the name an update with no new filename and no new family
// sniffs against: the stored one, exactly as at create, so config.toml stays
// code. The one exception is a stored .md name when the new content is
// unmistakably JSON (an object or an array) or an XML document: the stored name
// then stops speaking and the content retargets, as it does from a txt/toml/go
// base. Inline HTML or a bare number in markdown stays markdown. An explicit
// filename never comes through here, so a caller-given notes.md wins on create
// and on update (the same rule as the explicit .txt name).
func inheritedName(stored string, data []byte) string {
	if !strings.EqualFold(filepath.Ext(stored), ".md") {
		return stored
	}
	s := strings.TrimSpace(strings.TrimPrefix(string(data[:min(len(data), 8192)]), "\ufeff"))
	if strings.HasPrefix(s, "<?xml") || (strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")) && json.Valid(data) {
		return ""
	}
	return stored
}

func htmlDocument(s string) bool {
	return strings.HasPrefix(s, "<!doctype html") || strings.HasPrefix(s, "<html") || strings.Contains(s, "<html ") ||
		strings.Contains(s, "<head") || strings.Contains(s, "<body")
}

func firstElement(s string) string {
	for len(s) > 0 {
		s = strings.TrimSpace(s)
		if s == "" || s[0] != '<' {
			return ""
		}
		if strings.HasPrefix(s, "<!--") {
			if end := strings.Index(s, "-->"); end >= 0 {
				s = s[end+3:]
				continue
			}
			return ""
		}
		if strings.HasPrefix(s, "<?") || strings.HasPrefix(s, "<!") {
			if end := strings.IndexByte(s, '>'); end >= 0 {
				s = s[end+1:]
				continue
			}
			return ""
		}
		i := 1
		for i < len(s) && (s[i] == '/' || s[i] == '_' || s[i] == ':' || s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z' || s[i] >= '0' && s[i] <= '9' || s[i] == '-') {
			i++
		}
		return strings.ToLower(s[1:i])
	}
	return ""
}
