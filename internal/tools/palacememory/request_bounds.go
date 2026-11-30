package palacememory

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func boundedText(field, value string, max int, required bool) error {
	if required && value == "" {
		return invalid(field + " is required")
	}
	if !utf8.ValidString(value) || len([]byte(value)) > max {
		return invalid(field + " exceeds its UTF-8 byte bound")
	}
	if required && strings.TrimSpace(value) == "" {
		return invalid(field + " must not be blank")
	}
	return nil
}

func boundedList(field string, values []string) error {
	if len(values) > 100 {
		return invalid(fmt.Sprintf("%s exceeds 100 entries", field))
	}
	for _, value := range values {
		if err := boundedText(field, value, 256, true); err != nil {
			return err
		}
	}
	return nil
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}

func invalidCause(message, cause string) error {
	typed := seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/palacememory", Type: cause, Message: message}}
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message, Cause: typed}
}

// validateContent: create needs content. An update may omit it (the stored
// content is kept); an explicitly empty or blank content is refused on both,
// since replacing a body with nothing is never what an omitted field means.
func validateContent(p *request) error {
	if p.Memory.Content == nil {
		if *p.MemoryID > 0 {
			return nil
		}
		return invalid("memory.content is required when creating a memory (omit memory_id); on an update it may be left out to keep the stored content")
	}
	if *p.Memory.Content == "" {
		return invalid("memory.content is empty; leave it out to keep the stored content, or send the new text")
	}
	return boundedText("memory.content", *p.Memory.Content, seam.PalaceMemoryMaxContentBytes, true)
}
