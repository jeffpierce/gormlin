//go:build windows || darwin || linux

package cef

import (
	"bytes"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"
)

func externalResourceMIME(body []byte) string {
	const fallback = "application/octet-stream"
	if len(body) == 0 || looksLikeMarkup(body) {
		return fallback
	}
	prefix := body
	if len(prefix) > 512 {
		prefix = prefix[:512]
	}
	detected, _, err := mime.ParseMediaType(http.DetectContentType(prefix))
	if err != nil {
		return fallback
	}
	switch strings.ToLower(detected) {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return detected
	case "audio/mpeg", "audio/ogg", "audio/wav", "audio/wave", "audio/x-wav", "audio/aiff", "audio/x-aiff", "audio/flac", "audio/aac":
		return detected
	case "video/mp4", "video/webm", "video/ogg", "video/mpeg", "video/quicktime":
		return detected
	case "application/pdf":
		return detected
	case "text/plain":
		if safePlainText(body) {
			return "text/plain; charset=utf-8"
		}
	}
	return fallback
}

func looksLikeMarkup(body []byte) bool {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf}))
	return bytes.HasPrefix(trimmed, []byte("<"))
}

func safePlainText(body []byte) bool {
	if !utf8.Valid(body) {
		return false
	}
	for _, r := range string(body) {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' && r != '\f' {
			return false
		}
	}
	return true
}
