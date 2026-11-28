package message

import (
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const palacePromptLimit = 8192

// palacePromptScanLimit is how much of the operator input is scanned for
// credential-shaped spans before the excerpt is cut. Past it the excerpt's
// sensitivity is reported uncertain.
const palacePromptScanLimit = 1 << 20

func palaceHumanPrompt(cmd seam.SendCommand) string {
	text, _, _ := palaceHumanPromptBounded(cmd)
	return text
}

// palaceHumanPromptBounded copies only complete UTF-8 runes into a bounded
// excerpt; invalid input bytes become RuneError. It never mutates the input.
//
// Palace keeps the terms of credential-shaped text out of its diagnostics
// (internal/palace/whiff_sensitive_terms.go), but it only sees the excerpt: a
// key cut to "sk-ant-api03-Vx" or a quoted value cut before its closing quote
// matches no pattern there. So the input is scanned with internal/diag's
// patterns before it is cut (up to palacePromptScanLimit), the cut never falls
// inside a span (it moves back to where the span starts), and the spans the
// excerpt keeps are returned for the caller to hand Palace explicitly. When
// the input is longer than the scan, the sensitivity is uncertain.
func palaceHumanPromptBounded(cmd seam.SendCommand) (string, bool, seam.PalacePromptSensitivity) {
	var text strings.Builder
	const read = palacePromptScanLimit
	full := true
	appendContent := func(content seam.Content) bool {
		for _, block := range content.Blocks {
			if block.Type != seam.ContentBlockText || block.Text == "" {
				continue
			}
			if text.Len() != 0 {
				if text.Len() == read {
					return false
				}
				text.WriteByte('\n')
			}
			for _, r := range block.Text {
				if text.Len()+utf8.RuneLen(r) > read {
					return false
				}
				text.WriteRune(r)
			}
		}
		return true
	}
	if len(cmd.InboxBatch) == 0 {
		full = appendContent(cmd.Input)
	} else {
		for _, item := range cmd.InboxBatch {
			if item.Origin == "operator" && !appendContent(item.Content) {
				full = false
				break
			}
		}
	}
	scanned := text.String()
	masked, _ := diag.RedactTextPreservingLength(scanned)
	if len(masked) != len(scanned) {
		masked = scanned // never: the masking preserves length
	}
	truncated := !full || len(scanned) > palacePromptLimit
	excerpt := scanned
	if truncated {
		excerpt = scanned[:palacePromptCut(scanned, masked)]
	}
	sensitivity := seam.PalacePromptSensitivity{Spans: palacePromptSpans(excerpt, masked), Uncertain: !full}
	if len(excerpt) > 0 && len(excerpt) < palacePromptLimit {
		excerpt += "\n"
	}
	return excerpt, truncated, sensitivity
}

// palacePromptSpans is the credential-shaped substrings of excerpt, read off
// masked (the scanned input's masking, of which excerpt is a prefix).
func palacePromptSpans(excerpt, masked string) []string {
	var spans []string
	for start := 0; start < len(excerpt); {
		if masked[start] == excerpt[start] {
			start++
			continue
		}
		end := start
		for end < len(excerpt) && masked[end] != excerpt[end] {
			end++
		}
		for start > 0 && !utf8.RuneStart(excerpt[start]) {
			start--
		}
		for end < len(excerpt) && !utf8.RuneStart(excerpt[end]) {
			end++
		}
		spans = append(spans, excerpt[start:end])
		start = end
	}
	return spans
}

// palacePromptCut is the byte offset the excerpt is cut at: the last rune
// boundary at or before palacePromptLimit, moved back to the start of any
// credential-shaped span it falls inside.
func palacePromptCut(text, masked string) int {
	cut := palacePromptLimit
	if cut > len(text) {
		cut = len(text)
	}
	for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut--
	}
	if cut == 0 || cut == len(text) {
		return cut
	}
	if masked[cut-1] == text[cut-1] || masked[cut] == text[cut] {
		return cut // the cut is between spans, not inside one
	}
	for cut > 0 && masked[cut-1] != text[cut-1] {
		cut--
	}
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return cut
}
