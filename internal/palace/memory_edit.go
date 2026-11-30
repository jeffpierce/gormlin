package palace

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func memoryEditRefusal(message, cause string) error {
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

func applyMemoryEdits(content string, edits []seam.PalaceMemoryEdit) (string, error) {
	for i, edit := range edits {
		count := strings.Count(content, edit.Search)
		if count != 1 {
			match := "zero times"
			if count > 1 {
				match = fmt.Sprintf("%d times", count)
			}
			return "", fmt.Errorf("edit %d search matched %s", i+1, match)
		}
		replacement := ""
		if edit.Replace != nil {
			replacement = *edit.Replace
		}
		content = strings.Replace(content, edit.Search, replacement, 1)
	}
	return content, nil
}

func cloneMemoryStrings(values []string) []string {
	if values == nil {
		return nil
	}
	out := make([]string, len(values))
	copy(out, values)
	return out
}
