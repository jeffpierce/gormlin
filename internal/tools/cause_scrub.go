package tools

import (
	"regexp"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// userInfoPattern is any URL's userinfo (scheme://user[:password]@). A user
// part alone is often a token (https://<token>@host), and a database or ssh
// URL is as likely to carry a password as an http one.
var userInfoPattern = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/@\s]+@`)

// ScrubCauseText removes credential forms from error text bound for a unit
// event's cause and keeps the rest: Cookie and Set-Cookie header values,
// password, token and similar arguments, URL userinfo and known token shapes
// (diag.RedactOperatorSummary, then any userinfo it leaves).
func ScrubCauseText(text string) string {
	safe, _ := diag.RedactOperatorSummary(text)
	return userInfoPattern.ReplaceAllString(safe, "${1}<redacted>@")
}

// ScrubCause scrubs a cause's detail and every chain link (ScrubCauseText).
// Code, type and source are closed or host-authored and are left alone.
func ScrubCause(c seam.Cause) seam.Cause {
	c.Detail = ScrubCauseText(c.Detail)
	if len(c.Chain) > 0 {
		chain := make([]string, len(c.Chain))
		for i, link := range c.Chain {
			chain[i] = ScrubCauseText(link)
		}
		c.Chain = chain
	}
	return c
}
