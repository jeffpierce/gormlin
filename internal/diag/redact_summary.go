package diag

import "regexp"

// Operator-summary redaction is stricter than RedactText on purpose. A tool
// row's detail and the "tool call completed" receipt show a one-line summary
// of a call's arguments, so anything that looks like a credential, a cookie,
// a request body or inline file data is dropped. RedactText stays
// credential-focused: exec stdout/stderr goes back to the agent through it, and a broad
// field-name rule there would corrupt ordinary JSON output ("context_window",
// "keywords", "text") that the agent needs to read.
var (
	summaryCookieHeaderPattern   = regexp.MustCompile(`(?i)(\b(?:cookie|set-cookie)\s*:\s*)[^\r\n]+`)
	summaryCredentialFlagPattern = regexp.MustCompile(`(?i)((?:--?(?:cookie|password|passwd|token|secret|api[-_]?key|authorization|auth|user(?:name)?|data(?:-raw|-binary)?|body|content|json|input)|-d|-u)(?:\s+|=))("(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s]+)`)
	summaryURLCredentialPattern  = regexp.MustCompile(`(?i)(https?://[^/@\s:]+:)[^/@\s]+(@)`)
	summaryDataURLPattern        = regexp.MustCompile(`(?i)\bdata:(?:[^,\s;]+)?(?:;[^,\s]*)?,[^,\s]+`)
	// Preserve the summary-only fallback for abbreviated classic GitHub and
	// long-term AWS credentials. Full provider token patterns live in RedactText.
	summaryShortTokenPattern = regexp.MustCompile(`\b(?:` + githubClassicPATPrefix + `|` + awsLongTermKeyPrefix + `)[A-Za-z0-9_-]{12,}\b`)
)

// RedactOperatorSummary redacts a short operator-facing summary of tool
// arguments: everything RedactText removes, plus credential flags, cookie
// headers, URL user-info, data URLs, sensitive JSON fields and common
// abbreviated provider token shapes.
func RedactOperatorSummary(text string) (safe string, count int) {
	// Balanced JSON must run before regex rules can remove quotes/delimiters.
	safe, count = redactJSONText(text, true)
	var rawCount int
	safe, rawCount = RedactText(safe)
	count += rawCount
	keepPrefix := func(pattern *regexp.Regexp, groups int, suffix bool) {
		safe = pattern.ReplaceAllStringFunc(safe, func(match string) string {
			parts := pattern.FindStringSubmatch(match)
			if len(parts) != groups {
				return match
			}
			count++
			if suffix {
				return parts[1] + redactedValue + parts[2]
			}
			return parts[1] + redactedValue
		})
	}
	keepPrefix(summaryCookieHeaderPattern, 2, false)
	keepPrefix(summaryCredentialFlagPattern, 3, false)
	keepPrefix(summaryURLCredentialPattern, 3, true)
	safe = summaryDataURLPattern.ReplaceAllStringFunc(safe, func(string) string {
		count++
		return "data URL (content omitted)"
	})
	safe = summaryShortTokenPattern.ReplaceAllStringFunc(safe, func(string) string {
		count++
		return redactedValue
	})
	return safe, count
}
