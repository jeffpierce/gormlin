package standingagent

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	MaxDefinitions         = 128
	MaxIDBytes             = 128
	MaxDisplayNameRunes    = 128
	MaxInstructionsBytes   = 65536
	MaxPalaceDatabaseBytes = 256
)

type ValidationError struct{ Reason string }

func (e *ValidationError) Error() string {
	if e == nil || e.Reason == "" {
		return "standing-agent definition is invalid"
	}
	return "standing-agent definition is invalid: " + e.Reason
}

func validateID(id seam.OpaqueID) error {
	if !utf8.ValidString(string(id)) || len(id) == 0 || len(id) > MaxIDBytes ||
		strings.IndexFunc(string(id), unicode.IsSpace) >= 0 {
		return &ValidationError{Reason: fmt.Sprintf("standing agent ID must be 1..%d valid UTF-8 bytes with no whitespace", MaxIDBytes)}
	}
	return nil
}

// ValidateID applies the one standing-agent identity rule to agent_def Subjects.
func ValidateID(id seam.OpaqueID) error { return validateID(id) }
