package config

import (
	"fmt"
	"net/mail"
	"strings"
)

// validateReviewCoAuthorLines accepts complete Git trailer lines only. The
// operator owns both the identity and its explicit Co-Authored-By attribution.
func validateReviewCoAuthorLines(lines []string) error {
	for i, line := range lines {
		const prefix = "Co-Authored-By: "
		if !strings.HasPrefix(line, prefix) || strings.ContainsAny(line, "\r\n\x00") {
			return fmt.Errorf("entry %d must be one complete Co-Authored-By trailer", i)
		}
		identity := strings.TrimSpace(strings.TrimPrefix(line, prefix))
		parsed, err := mail.ParseAddress(identity)
		if err != nil || parsed.Name == "" || parsed.Address == "" || !strings.Contains(identity, "<") {
			return fmt.Errorf("entry %d must contain a display name and email address", i)
		}
	}
	return nil
}
