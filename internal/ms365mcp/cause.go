package ms365mcp

import (
	"fmt"
	"strings"
)

// aadstsMeaning explains the sign-in failures an operator can fix. Entra's own
// error_description is never shown: it can name the user.
var aadstsMeaning = map[string]string{
	"AADSTS700016": "the client ID is not registered in this tenant: check the application (client) ID and the tenant ID",
	"AADSTS65001":  "consent was not granted: a tenant admin must grant admin consent for the delegated permissions",
	"AADSTS65004":  "the user declined consent",
	"AADSTS50105":  "the user is not assigned to the app: add them (or their group) under Enterprise applications, Users and groups",
	"AADSTS50020":  "the account belongs to a different tenant than the app: use that tenant's ID or make the app multi-tenant",
	"AADSTS700025": "the app is registered as a confidential client: turn on Allow public client flows",
	"AADSTS50011":  "the redirect URI is not registered: add http://localhost under Mobile and desktop applications",
	"AADSTS900144": "the client ID is missing or empty",
	"AADSTS53003":  "Conditional Access blocked the sign-in",
	"AADSTS90002":  "the tenant ID was not found",
	"AADSTS90014":  "a required field is missing from the sign-in request",
}

// signInCause turns a failed sign-in's captured output into one safe cause.
func signInCause(res childResult) string {
	if res.err != nil {
		return "sign_in_aborted: " + res.err.Error()
	}
	text := res.stderr + "\n" + res.stdout
	if code := aadsts.FindString(text); code != "" {
		if meaning, ok := aadstsMeaning[code]; ok {
			return fmt.Sprintf("sign_in_failed: %s: %s", code, meaning)
		}
		return fmt.Sprintf("sign_in_failed: %s (see the Microsoft error number in Entra's sign-in logs)", code)
	}
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "user_cancelled") || strings.Contains(lower, "user cancelled"):
		return "sign_in_cancelled: the browser sign-in was closed before it finished"
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out"):
		return "sign_in_timeout: no sign-in completed in the browser in time"
	}
	return fmt.Sprintf("sign_in_failed: exit %d: %s", res.exit, redactLine(lastLine(res.stderr+"\n"+res.stdout))) + res.overflowNote()
}
