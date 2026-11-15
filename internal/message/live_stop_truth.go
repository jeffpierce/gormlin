package message

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func failedLiveControl(command seam.LiveControlCommand, reason, source string, err error) seam.LiveControlResult {
	result := noEffectControl(command, reason)
	result.Failure = liveControlFailure(source, err)
	return result
}

func liveControlFailure(source string, err error) *seam.LiveControlFailure {
	code := "unclassified"
	var typed seam.TypedError
	if errors.As(err, &typed) && safeLiveCauseCode(typed.UnderlyingCause.Type) {
		code = typed.UnderlyingCause.Type
	}
	// Never expose a response body or multiline transcript as a diagnostic.
	raw := strings.SplitN(err.Error(), "\n", 2)[0]
	if i := strings.IndexAny(raw, "{<"); i >= 0 {
		raw = raw[:i] + "[content omitted]"
	}
	message, _ := diag.RedactOperatorSummary(raw)
	message = strings.TrimSpace(message)
	if len(message) > 512 {
		message = message[:512]
		for !utf8.ValidString(message) {
			message = message[:len(message)-1]
		}
	}
	if message == "" {
		message = "Control failed; details unavailable."
	}
	return &seam.LiveControlFailure{Source: source, Code: code, Message: message}
}

func safeLiveCauseCode(code string) bool {
	if len(code) == 0 || len(code) > 80 {
		return false
	}
	for _, c := range code {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
