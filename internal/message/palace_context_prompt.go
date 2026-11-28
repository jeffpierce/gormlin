package message

import (
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const palacePromptLimit = 8192

// palacePromptLookahead is how far past palacePromptLimit the excerpt reads
// to see whether the cut falls inside a credential-shaped span.
const palacePromptLookahead = 4096

func palaceHumanPrompt(cmd seam.SendCommand) string {
	text, _ := palaceHumanPromptBounded(cmd)
	return text
}

// palaceHumanPromptBounded copies only complete UTF-8 runes into a bounded
// excerpt; invalid input bytes become RuneError. It never mutates the input.
//
// The cut never falls inside a credential-shaped span (internal/diag's
// patterns). Palace protects the terms of every such span it is handed from
// its diagnostics (internal/palace/whiff_sensitive_terms.go), but it only sees
// the excerpt: a key cut to "sk-ant-api03-Vx" or a quoted value cut before its
// closing quote matches no pattern there, and its fragments would read as
// ordinary words. So the excerpt is read palacePromptLookahead bytes past the
// limit and, when the limit lands inside a span, the cut moves back to where
// the span starts. Recall then sees each credential whole or not at all.
func palaceHumanPromptBounded(cmd seam.SendCommand) (string, bool) {
	var text strings.Builder
	const read = palacePromptLimit + palacePromptLookahead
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
	excerpt := text.String()
	truncated := !full || len(excerpt) > palacePromptLimit
	if truncated {
		excerpt = excerpt[:palacePromptCut(excerpt)]
	}
	if len(excerpt) > 0 && len(excerpt) < palacePromptLimit {
		excerpt += "\n"
	}
	return excerpt, truncated
}

// palacePromptCut is the byte offset the excerpt is cut at: the last rune
// boundary at or before palacePromptLimit, moved back to the start of any
// credential-shaped span it falls inside.
func palacePromptCut(text string) int {
	cut := palacePromptLimit
	if cut > len(text) {
		cut = len(text)
	}
	for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut--
	}
	masked, _ := diag.RedactTextPreservingLength(text)
	if len(masked) != len(text) || cut == 0 || cut == len(text) {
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
