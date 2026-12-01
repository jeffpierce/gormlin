package bridge

import (
	"regexp"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var imageObjectDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var imageLoadStatusCause = regexp.MustCompile(`^Saved image could not be loaded \([1-5][0-9]{2}\)\.$`)

var imageWarningMu sync.Mutex
var imageWarnings = map[string]struct{}{}

func firstImageWarning(report imageNotPresented) bool {
	key := report.digest + "\x00" + report.cause
	imageWarningMu.Lock()
	defer imageWarningMu.Unlock()
	if _, exists := imageWarnings[key]; exists {
		return false
	}
	imageWarnings[key] = struct{}{}
	return true
}

type imageNotPresented struct{ digest, source, cause string }

func imageNotPresentedReport(event seam.UIEvent) (imageNotPresented, bool) {
	if event.Event != "chat.image.not_presented" || event.Level != seam.UIEventWarn || event.Surface != seam.UISurfaceChat || event.ConversationID == "" {
		return imageNotPresented{}, false
	}
	get := func(key string) string { value, _ := event.Fields[key].(string); return value }
	digest, source, cause := get("object_digest"), get("source"), uiImageFailureCause(event.Cause)
	size, sizeOK := event.Fields["size_bytes"].(float64)
	if len(digest) != 64 || !imageObjectDigest.MatchString(digest) || cause == "" ||
		(sizeOK && (size < 0 || size != float64(int64(size)))) || (!sizeOK && event.Fields["size_bytes"] != nil) {
		return imageNotPresented{}, false
	}
	if source != "child_result" && source != "generated" && source != "tool" {
		return imageNotPresented{}, false
	}
	return imageNotPresented{digest: digest, source: source, cause: cause}, true
}

func uiImageFailureCause(value string) string {
	var cleaned strings.Builder
	for _, r := range scrubUIValue(value) {
		if r == '\r' || r == '\n' || r == '\t' || r < 0x20 {
			continue
		}
		cleaned.WriteRune(r)
	}
	value = strings.TrimSpace(cleaned.String())
	if value == "" {
		return ""
	}
	switch value {
	case "Saved image reference was invalid.", "Saved image type was unsupported.", "Saved image size was unavailable.",
		"Image exceeded its saved size.", "Image was truncated.", "Saved image digest did not match.",
		"Image preview was unavailable.", "Image preview unavailable.", "The image could not be decoded.", "Image reference was unsupported.":
		return value
	}
	if imageLoadStatusCause.MatchString(value) {
		return value
	}
	return "Image preview failed."
}

func trustedSurfaceKind(kind string) string {
	if kind == "phone" {
		return "phone"
	}
	return "desktop"
}
