package artifact

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/objects"
)

func validate(title, family string, size int64) error {
	if !validFamily(family) {
		return fmt.Errorf("ERR-ARTIFACT-INVALID: unsupported artifact family")
	}
	if size > MaxFile {
		return fmt.Errorf("ERR-ARTIFACT-OVERSIZE: file exceeds 128 MiB")
	}
	if title == "" || len([]rune(title)) > 200 {
		return fmt.Errorf("ERR-ARTIFACT-INVALID: title must be 1-200 characters")
	}
	return nil
}
func validFamily(f string) bool {
	switch f {
	case "image", "svg", "html", "mermaid", "markdown", "code", "text", "spreadsheet", "pdf", "document", "presentation", "audio", "video", "archive", "file":
		return true
	}
	return false
}
func versionAt(row manifest, v int) (Version, error) {
	if v == 0 {
		v = len(row.Versions)
	}
	if v < 1 || v > len(row.Versions) {
		return Version{}, fmt.Errorf("artifact version unavailable")
	}
	return row.Versions[v-1], nil
}
func normalizeLegacy(v Version) Version {
	if v.Family != "" {
		return v
	}
	v.Family, v.MediaType, v.Filename, v.Language = legacyKind(v.Kind)
	if v.CreatedAt == "" {
		// Legacy manifests did not persist a timestamp. Use a stable sentinel
		// instead of making every read appear to be a new artifact revision.
		v.CreatedAt = "1970-01-01T00:00:00Z"
	}
	ref := objects.Ref{Digest: v.Digest, MediaType: v.MediaType, Size: v.Size}
	v.URI = objects.Store{}.URI(ref)
	return v
}
func legacyKind(kind string) (string, string, string, string) {
	switch kind {
	case "html":
		return "html", "text/html", "artifact.html", ""
	case "svg":
		return "svg", "image/svg+xml", "artifact.svg", ""
	case "markdown":
		return "markdown", "text/markdown", "artifact.md", ""
	case "mermaid":
		return "mermaid", "text/plain", "artifact.mmd", ""
	}
	return "text", "text/plain", "artifact.txt", ""
}
func familyFor(v Version) string {
	if v.Family != "" {
		return v.Family
	}
	f, _, _, _ := legacyKind(v.Kind)
	return f
}
func mediaFor(v Version) string {
	if v.MediaType != "" {
		return v.MediaType
	}
	_, m, _, _ := legacyKind(v.Kind)
	return m
}
func textFamily(f string) bool {
	return f == "html" || f == "svg" || f == "mermaid" || f == "markdown" || f == "code" || f == "text"
}
func receipt(id string, version int, v Version) Receipt {
	v = normalizeLegacy(v)
	v.Title = receiptText(v.Title, 200, 450)
	v.Filename = receiptText(v.Filename, 255, 550)
	v.Language = receiptText(v.Language, 64, 100)
	return Receipt{Schema: "gormlin.artifact.receipt.v1", ID: id, Version: version, Title: v.Title, Family: v.Family, MediaType: v.MediaType, Filename: v.Filename, Language: v.Language, Digest: v.Digest, Size: v.Size, URI: v.URI, Conversation: v.Conversation, Author: v.Author, Operation: v.Operation, CreatedAt: v.CreatedAt}
}

func receiptText(s string, chars, jsonBytes int) string {
	r := []rune(cleanReceiptText(s, chars))
	for len(r) > 0 {
		b, _ := json.Marshal(string(r))
		if len(b) <= jsonBytes {
			return string(r)
		}
		r = r[:len(r)-1]
	}
	return ""
}

func cleanReceiptText(s string, max int) string {
	r := make([]rune, 0, min(len([]rune(s)), max))
	for _, c := range s {
		if !unicode.IsControl(c) {
			r = append(r, c)
		}
		if len(r) == max {
			break
		}
	}
	return string(r)
}
func compatibleFilename(name, family, media string) string {
	if name == "" {
		return ""
	}
	if _, named := namedCodeLanguage(name); named && family == "code" {
		return name
	}
	ext := strings.ToLower(filepath.Ext(name))
	if info, ok := extensions[ext]; ok && info.family == family && info.mediaType == media {
		return name
	}
	if family == "text" && keepTextExtension(detected{family: family}, name).extension != "" {
		return name
	}
	preferred := extensionFor(detected{family: family, mediaType: media})
	switch media {
	case "image/jpeg":
		preferred = ".jpg"
	case "text/html":
		preferred = ".html"
	case "text/markdown":
		preferred = ".md"
	case "application/yaml":
		preferred = ".yaml"
	case "text/javascript":
		preferred = ".js"
	case "text/typescript":
		preferred = ".ts"
	}
	// Map order is random: keep the preferred extension when it fits, else the
	// lexicographically first one, so an update names the file the same way every time.
	best := ""
	for ext, info := range extensions {
		if ext == ".jpeg" || info.family != family || info.mediaType != media {
			continue
		}
		if ext == preferred {
			best = ext
			break
		}
		if best == "" || ext < best {
			best = ext
		}
	}
	if best != "" {
		preferred = best
	}
	return strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)) + preferred
}

// updateLanguage decides the language of a new version. A caller that named the
// family (the handler always does, from the new name and bytes) has already
// derived the language, and an empty one is the answer: config.toml replaced by
// SVG, or a Dockerfile renamed Makefile, must not keep language=toml/dockerfile.
// Only a caller that left the family to the previous version inherits its language.
func updateLanguage(language string, familyGiven bool, previous string) string {
	if language == "" && !familyGiven {
		return previous
	}
	return language
}
func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'f' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
