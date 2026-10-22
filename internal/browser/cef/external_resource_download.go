//go:build windows || darwin || linux

package cef

import (
	"mime"
	"net/url"
	"strings"
)

func externalObjectDownload(u *url.URL) (bool, string, bool) {
	if u == nil {
		return false, "", false
	}
	if u.RawQuery == "" && !u.ForceQuery {
		return false, "", true
	}
	values, err := url.ParseQuery(u.RawQuery)
	if err != nil || u.RawQuery == "" {
		return false, "", false
	}
	download := values["download"]
	if len(download) != 1 || download[0] != "1" || len(values) > 2 {
		return false, "", false
	}
	for key := range values {
		if key != "download" && key != "filename" {
			return false, "", false
		}
	}
	filename := ""
	if names, ok := values["filename"]; ok {
		if len(names) != 1 || !safeExternalFilename(names[0]) {
			return false, "", false
		}
		filename = names[0]
	}
	return true, filename, true
}

func safeExternalFilename(name string) bool {
	if name == "" || len(name) > 120 || strings.TrimSpace(name) != name || name == "." || name == ".." || strings.HasSuffix(name, ".") {
		return false
	}
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune(" ._-", r)) {
			return false
		}
	}
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false
	}
	return true
}

func externalDownloadDisposition(filename, mediaType string) string {
	if filename == "" {
		filename = "mcp-result" + externalFilenameExtension(mediaType)
	}
	if !safeExternalFilename(filename) {
		return ""
	}
	return `attachment; filename="` + filename + `"`
}

func externalFilenameExtension(mediaType string) string {
	parsed, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return ".bin"
	}
	switch strings.ToLower(parsed) {
	case "application/json":
		return ".json"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	case "audio/wav", "audio/wave", "audio/x-wav":
		return ".wav"
	case "audio/mpeg":
		return ".mp3"
	case "audio/ogg":
		return ".ogg"
	default:
		return ".bin"
	}
}
