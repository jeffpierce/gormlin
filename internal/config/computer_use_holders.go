package config

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxComputerUseHolders   = 16
	maxComputerUseHolderLen = 128
)

// DefaultComputerUseHolders is the project lead's 2026-09-24 ruling: only the standing
// prime agent holds the one cursor.
func DefaultComputerUseHolders() []string { return []string{string(seam.StandingAgentID)} }

// validateComputerUseHolders accepts standing-agent identities only: non-empty,
// bounded, free of whitespace and control characters, and unique. An empty list
// is valid and means no agent may hold computer_use.
func validateComputerUseHolders(holders []string) error {
	if len(holders) > maxComputerUseHolders {
		return fmt.Errorf("at most %d holders are allowed", maxComputerUseHolders)
	}
	seen := make(map[string]bool, len(holders))
	for i, holder := range holders {
		if holder == "" || len(holder) > maxComputerUseHolderLen {
			return fmt.Errorf("entry %d must be 1 to %d bytes", i, maxComputerUseHolderLen)
		}
		if strings.IndexFunc(holder, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
			return fmt.Errorf("entry %d must not contain whitespace or control characters", i)
		}
		if seen[holder] {
			return fmt.Errorf("entry %d repeats %q", i, holder)
		}
		seen[holder] = true
	}
	return nil
}
