package diag

import (
	"log/slog"
	"net/http"
	"regexp"
	"strings"
)

const (
	redactedValue          = "<redacted>"
	awsLongTermKeyPrefix   = "AKIA"
	githubClassicPATPrefix = "ghp_"
)

var (
	authorizationPattern  = regexp.MustCompile(`(?i)(\b(?:authorization|proxy-authorization)\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?("(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s,;]+)`)
	textCredentialPattern = regexp.MustCompile(`(?i)(\b(?:x-api-key|[A-Z0-9_]*API_KEY|[A-Z0-9_]*(?:PASSWORD|PASSWD)|[\w-]*token[\w-]*|[\w-]*secret[\w-]*)\s*[:=]\s*)("(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s,;]+)`)
	bearerPattern         = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	knownKeyPattern       = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{20,}|sk-(?:proj-|svcacct-|live-|test-)?[A-Za-z0-9_-]{32,}|AIza[0-9A-Za-z_-]{30,})\b`)
	bareCredentialPattern = regexp.MustCompile(`\b(?:eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|(?:` + awsLongTermKeyPrefix + `|ASIA)[0-9A-Z]{16}\b|(?:` + githubClassicPATPrefix + `|gh[ousr]_)[A-Za-z0-9_-]{36,}|(?:github_pat_|xox[abprs]-)[A-Za-z0-9_-]{12,})`)
)

// RedactText removes known credential-shaped text while preserving the key or
// scheme. The count reports replaced credential values, not occurrences of
// harmless matching field names.
func RedactText(text string) (safe string, count int) {
	safe, count = redactJSONText(text, false)
	safe = authorizationPattern.ReplaceAllStringFunc(safe, func(match string) string {
		parts := authorizationPattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		count++
		return parts[1] + redactedValue
	})
	safe = textCredentialPattern.ReplaceAllStringFunc(safe, func(match string) string {
		parts := textCredentialPattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		count++
		return parts[1] + redactedValue
	})
	safe = bearerPattern.ReplaceAllStringFunc(safe, func(match string) string {
		count++
		return "Bearer " + redactedValue
	})
	for _, pattern := range []*regexp.Regexp{knownKeyPattern, bareCredentialPattern} {
		safe = pattern.ReplaceAllStringFunc(safe, func(string) string {
			count++
			return redactedValue
		})
	}
	return safe, count
}

// RedactTextPreservingLength masks matches byte-for-byte so output projections
// can keep their original byte offsets and page cursors. It uses the same
// credential patterns as RedactText.
func RedactTextPreservingLength(text string) (safe string, count int) {
	redacted, _, count := maskPreservingLength(text, jsonRedactions(text, false))
	return string(redacted), count
}

// maskPreservingLength masks the given JSON spans and then every credential
// pattern that does not overlap one. It returns the masked text, which bytes
// were masked, and how many values that was.
func maskPreservingLength(text string, spans []jsonRedaction) (redacted []byte, masked []bool, count int) {
	redacted = []byte(text)
	masked = make([]bool, len(redacted))
	for _, span := range spans {
		count++
		for i := span.start; i < span.end; i++ {
			redacted[i] = '*'
			masked[i] = true
		}
	}
	for _, pattern := range []*regexp.Regexp{authorizationPattern, textCredentialPattern, bearerPattern, knownKeyPattern, bareCredentialPattern} {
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

// LazyValue defers construction of an expensive log value until a handler
// actually handles the record. A handler that rejects the record never calls
// LogValue.
type LazyValue func() string

var _ slog.LogValuer = LazyValue(nil)

// LogValue implements slog.LogValuer.
func (v LazyValue) LogValue() slog.Value {
	return slog.StringValue(v())
}

// Redact returns a deep copy of h with credential-bearing headers replaced by
// a fixed marker. The input map and its value slices are never modified.
func Redact(h http.Header) http.Header {
	if h == nil {
		return nil
	}

	out := make(http.Header, len(h))
	for name, values := range h {
		if isSensitiveHeader(name) {
			out[name] = []string{redactedValue}
			continue
		}

		if values == nil {
			out[name] = nil
			continue
		}
		copied := make([]string, len(values))
		copy(copied, values)
		out[name] = copied
	}
	return out
}

// RedactMap returns a copy of m with credential-bearing entries replaced by a
// fixed marker. The input map is never modified.
func RedactMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}

	out := make(map[string]string, len(m))
	for name, value := range m {
		if isSensitiveHeader(name) {
			out[name] = redactedValue
		} else {
			out[name] = value
		}
	}
	return out
}

// With adds the diagnostic correlation attributes. module is always present;
// empty operation and trace IDs are omitted rather than recorded as empty.
func With(l *slog.Logger, module, opID, traceID string) *slog.Logger {
	attrs := []any{"module", module}
	if opID != "" {
		attrs = append(attrs, "op_id", opID)
	}
	if traceID != "" {
		attrs = append(attrs, "trace_id", traceID)
	}
	return l.With(attrs...)
}

// Receipt marks a log record as a durable diagnostic receipt.
func Receipt(l *slog.Logger) *slog.Logger {
	return l.With("receipt", true)
}

func isSensitiveHeader(name string) bool {
	canonical := http.CanonicalHeaderKey(name)
	if canonical == "" {
		// Invalid HTTP field names have no canonical form. Still inspect the
		// supplied name so a malformed key cannot bypass token/secret redaction.
		canonical = name
	}
	canonical = strings.ToLower(canonical)

	switch canonical {
	case "authorization", "proxy-authorization", "x-api-key", "cookie", "set-cookie":
		return true
	default:
		return strings.Contains(canonical, "token") || strings.Contains(canonical, "secret")
	}
}
