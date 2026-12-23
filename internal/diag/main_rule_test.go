package diag

import (
	"encoding/json"
	"regexp"
	"strings"
)

// The masking rule as main had it at 47a03bbb6, before credential_name.go:
// redact.go, redact_json.go and redact_summary.go with a "main" in front of
// each name and nothing else changed (jsonSpace, quotedEnd and jsonValueEnd
// are the same on both sides). It is the floor redact_floor_test.go compares
// with. Do not update it when the rule changes.
var (
	mainAuthorizationPattern  = regexp.MustCompile(`(?i)(\b(?:authorization|proxy-authorization)\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?("(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s,;]+)`)
	mainTextCredentialPattern = regexp.MustCompile(`(?i)(\b(?:x-api-key|[A-Z0-9_]*API_KEY|[A-Z0-9_]*(?:PASSWORD|PASSWD)|[\w-]*token[\w-]*|[\w-]*secret[\w-]*)\s*[:=]\s*)("(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s,;]+)`)
	mainBearerPattern         = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	mainKnownKeyPattern       = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{20,}|sk-(?:proj-|svcacct-|live-|test-)?[A-Za-z0-9_-]{32,}|AIza[0-9A-Za-z_-]{30,})\b`)
	mainBareCredentialPattern = regexp.MustCompile(`\b(?:eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|(?:` + awsLongTermKeyPrefix + `|ASIA)[0-9A-Z]{16}\b|(?:` + githubClassicPATPrefix + `|gh[ousr]_)[A-Za-z0-9_-]{36,}|(?:github_pat_|xox[abprs]-)[A-Za-z0-9_-]{12,})`)
)

func mainRedactText(text string) (safe string, count int) {
	safe, count = mainRedactJSONText(text, false)
	safe = mainAuthorizationPattern.ReplaceAllStringFunc(safe, func(match string) string {
		parts := mainAuthorizationPattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		count++
		return parts[1] + redactedValue
	})
	safe = mainTextCredentialPattern.ReplaceAllStringFunc(safe, func(match string) string {
		parts := mainTextCredentialPattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		count++
		return parts[1] + redactedValue
	})
	safe = mainBearerPattern.ReplaceAllStringFunc(safe, func(match string) string {
		count++
		return "Bearer " + redactedValue
	})
	for _, pattern := range []*regexp.Regexp{mainKnownKeyPattern, mainBareCredentialPattern} {
		safe = pattern.ReplaceAllStringFunc(safe, func(string) string {
			count++
			return redactedValue
		})
	}
	return safe, count
}

func mainRedactTextPreservingLength(text string) (safe string, count int) {
	redacted, _, count := mainMaskPreservingLength(text, mainJsonRedactions(text, false))
	return string(redacted), count
}

func mainMaskPreservingLength(text string, spans []jsonRedaction) (redacted []byte, masked []bool, count int) {
	redacted = []byte(text)
	masked = make([]bool, len(redacted))
	for _, span := range spans {
		count++
		for i := span.start; i < span.end; i++ {
			redacted[i] = '*'
			masked[i] = true
		}
	}
	for _, pattern := range []*regexp.Regexp{mainAuthorizationPattern, mainTextCredentialPattern, mainBearerPattern, mainKnownKeyPattern, mainBareCredentialPattern} {
		for _, span := range pattern.FindAllIndex(redacted, -1) {
			overlap := false
			for index := span[0]; index < span[1]; index++ {
				if masked[index] {
					overlap = true
					break
				}
			}
			if overlap {
				continue
			}
			count++
			for index := span[0]; index < span[1]; index++ {
				redacted[index] = '*'
				masked[index] = true
			}
		}
	}
	return redacted, masked, count
}

func mainJsonRedactions(text string, summary bool) []jsonRedaction {
	var spans []jsonRedaction
	for i := 0; i < len(text); {
		if text[i] != '"' {
			i++
			continue
		}
		end := quotedEnd(text, i)
		if end == len(text) && text[end-1] != '"' {
			break
		}
		var decoded string
		if json.Unmarshal([]byte(text[i:end]), &decoded) != nil {
			i++
			continue
		}
		next := jsonSpace(text, end)
		if next < len(text) && text[next] == ':' {
			start := jsonSpace(text, next+1)
			if mainSensitiveJSONKey(decoded, summary) && start < len(text) {
				finish := jsonValueEnd(text, start)
				spans = append(spans, jsonRedaction{start, finish, `"` + redactedValue + `"`})
				i = finish
				continue
			}
		} else if strings.Contains(decoded, `"`) {
			// A JSON-encoded command/body can itself contain JSON. Re-encode only
			// strings whose contents changed; retain ordinary strings byte-for-byte.
			safe, n := mainRedactJSONText(decoded, summary)
			if n != 0 {
				encoded, _ := json.Marshal(safe)
				spans = append(spans, jsonRedaction{i, end, string(encoded)})
			}
		}
		i = end
	}
	return spans
}

func mainRedactJSONText(text string, summary bool) (string, int) {
	spans := mainJsonRedactions(text, summary)
	if len(spans) == 0 {
		return text, 0
	}
	var out strings.Builder
	previous := 0
	for _, span := range spans {
		out.WriteString(text[previous:span.start])
		out.WriteString(span.replacement)
		previous = span.end
	}
	out.WriteString(text[previous:])
	return out.String(), len(spans)
}

func mainSensitiveJSONKey(key string, summary bool) bool {
	key = strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(key))
	if summary {
		for _, word := range []string{"apikey", "token", "secret", "password", "credential", "cookie", "authorization", "body", "content", "transcript", "filedata", "filecontent", "base64"} {
			if strings.Contains(key, word) {
				return true
			}
		}
	}
	switch key {
	case "authorization", "proxyauthorization", "cookie", "setcookie", "password", "passwd", "credential", "credentials", "privatekey":
		return true
	}
	return strings.HasSuffix(key, "apikey") || strings.HasSuffix(key, "token") || strings.HasSuffix(key, "secret")
}

var (
	mainSummaryCookieHeaderPattern   = regexp.MustCompile(`(?i)(\b(?:cookie|set-cookie)\s*:\s*)[^\r\n]+`)
	mainSummaryCredentialFlagPattern = regexp.MustCompile(`(?i)((?:--?(?:cookie|password|passwd|token|secret|api[-_]?key|authorization|auth|user(?:name)?|data(?:-raw|-binary)?|body|content|json|input)|-d|-u)(?:\s+|=))("(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s]+)`)
	mainSummaryURLCredentialPattern  = regexp.MustCompile(`(?i)(https?://[^/@\s:]+:)[^/@\s]+(@)`)
	mainSummaryDataURLPattern        = regexp.MustCompile(`(?i)\bdata:(?:[^,\s;]+)?(?:;[^,\s]*)?,[^,\s]+`)
	// Preserve the summary-only fallback for abbreviated classic GitHub and
	// long-term AWS credentials. Full provider token patterns live in mainRedactText.
	mainSummaryShortTokenPattern = regexp.MustCompile(`\b(?:` + githubClassicPATPrefix + `|` + awsLongTermKeyPrefix + `)[A-Za-z0-9_-]{12,}\b`)
)

func mainRedactOperatorSummary(text string) (safe string, count int) {
	// Balanced JSON must run before regex rules can remove quotes/delimiters.
	safe, count = mainRedactJSONText(text, true)
	var rawCount int
	safe, rawCount = mainRedactText(safe)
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
	keepPrefix(mainSummaryCookieHeaderPattern, 2, false)
	keepPrefix(mainSummaryCredentialFlagPattern, 3, false)
	keepPrefix(mainSummaryURLCredentialPattern, 3, true)
	safe = mainSummaryDataURLPattern.ReplaceAllStringFunc(safe, func(string) string {
		count++
		return "data URL (content omitted)"
	})
	safe = mainSummaryShortTokenPattern.ReplaceAllStringFunc(safe, func(string) string {
		count++
		return redactedValue
	})
	return safe, count
}
