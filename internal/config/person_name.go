package config

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PersonNameMaxChars bounds what the person asks their agents to call them, in
// Unicode code points. The Admin and setup fields apply the same bound.
const PersonNameMaxChars = 64

// NormalizePersonName trims surrounding white space; the stored value is the
// trimmed one, and an empty result means no name is set.
func NormalizePersonName(name string) string { return strings.TrimSpace(name) }

// validatePersonName is the one host rule for the person's name: empty (not
// set), or at most PersonNameMaxChars code points of letters in any script, their
// combining marks, spaces, apostrophes and hyphens, with at least one letter.
// The reason never repeats the value, because rejections are logged.
func validatePersonName(name string) error {
	if name == "" {
		return nil
	}
	if name != NormalizePersonName(name) || !utf8.ValidString(name) {
		return &FieldError{Field: "PersonName", Reason: "must not start or end with white space"}
	}
	if utf8.RuneCountInString(name) > PersonNameMaxChars {
		return &FieldError{Field: "PersonName", Reason: fmt.Sprintf("must be %d characters or fewer", PersonNameMaxChars)}
	}
	letter := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r):
			letter = true
		case unicode.Is(unicode.M, r), r == ' ', r == '\'', r == '’', r == '-', r == '‐':
		default:
			return &FieldError{Field: "PersonName", Reason: "may use only letters, spaces, apostrophes and hyphens"}
		}
	}
	if !letter {
		return &FieldError{Field: "PersonName", Reason: "must include at least one letter"}
	}
	return nil
}

// applyPersonNameGeneral stores the trimmed name from a General patch; the
// snapshot validation that ends every apply runs validatePersonName on it.
func applyPersonNameGeneral(c Config, patch *seam.GeneralPatch) Config {
	if patch != nil && patch.PersonName != nil {
		c.PersonName = NormalizePersonName(*patch.PersonName)
	}
	return c
}

// liveIdentity reads, for a turn being prepared, the person's name and the
// database the setup profile routes the about role to, without the whole-snapshot
// copy Current makes.
func (a *Authority) liveIdentity() (string, string) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config.PersonName, seam.SetupAboutDatabase(a.config.PalaceProfiles)
}

// CreatedNew reports whether this authority created the profile's settings when
// it opened (none were saved). A new profile's setup keys on it (the about
// database); every profile opened from saved settings is an existing one.
func (a *Authority) CreatedNew() bool {
	if a == nil {
		return false
	}
	return a.createdNew
}

// renderPersonName is the boot receipt's value for the name: whether it is set
// and its length, never the name itself.
func renderPersonName(name string) string {
	if name == "" {
		return "set=false"
	}
	return fmt.Sprintf("set=true chars=%d", utf8.RuneCountInString(name))
}
