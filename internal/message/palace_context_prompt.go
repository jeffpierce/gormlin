package message

import (
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const palacePromptLimit = 8192

func palaceHumanPrompt(cmd seam.SendCommand) string {
	text, _ := palaceHumanPromptBounded(cmd)
	return text
}

// palaceHumanPromptBounded copies only complete UTF-8 runes into a bounded
// excerpt; invalid input bytes become RuneError. It never mutates the input.
func palaceHumanPromptBounded(cmd seam.SendCommand) (string, bool) {
	var text strings.Builder
	truncated := false
	appendContent := func(content seam.Content) bool {
		for _, block := range content.Blocks {
			if block.Type != seam.ContentBlockText || block.Text == "" {
				continue
			}
			if text.Len() != 0 {
				if text.Len() == palacePromptLimit {
					return false
				}
				text.WriteByte('\n')
			}
			for _, r := range block.Text {
				if text.Len()+utf8.RuneLen(r) > palacePromptLimit {
					return false
				}
				text.WriteRune(r)
			}
		}
		return true
	}
	if len(cmd.InboxBatch) == 0 {
		truncated = !appendContent(cmd.Input)
	} else {
		for _, item := range cmd.InboxBatch {
			if item.Origin == "operator" && !appendContent(item.Content) {
				truncated = true
				break
			}
		}
	}
	if text.Len() > 0 && text.Len() < palacePromptLimit {
		text.WriteByte('\n')
	}
	return text.String(), truncated
}
