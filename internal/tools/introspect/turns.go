package introspect

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type block struct {
	redacted        bool
	text            string
	signatureLength int
	placeholder     string
}
type turn struct {
	number      int
	anchor      string
	blocks      []block
	tools       []string
	interrupted bool
}

func buildTurns(input []Turn) []turn {
	out := make([]turn, 0, len(input))
	for i, item := range input {
		t := turn{number: i + 1, anchor: preview(contentText(item.Input)), interrupted: item.Interrupted}
		if item.Response != nil {
			for _, b := range item.Response.Blocks {
				switch b.Type {
				case seam.ContentBlockReasoning:
					if b.ProviderPart != nil && b.ProviderPart.Format == seam.AnthropicRedactedThinkingV1 {
						t.blocks = append(t.blocks, block{redacted: true, signatureLength: len(b.ProviderPart.Signature)})
					} else if b.ProviderPart != nil && b.ProviderPart.Format == seam.OpenAIEncryptedReasoningV1 && strings.TrimSpace(b.Text) == "" {
						t.blocks = append(t.blocks, block{redacted: true, placeholder: "[encrypted reasoning recorded; provider supplied no readable summary]"})
					} else {
						t.blocks = append(t.blocks, block{text: b.Text})
					}
				case seam.ContentBlockToolUse:
					if b.ToolCall != nil {
						t.tools = append(t.tools, b.ToolCall.Name)
					}
				}
			}
		}
		out = append(out, t)
	}
	return out
}

func contentText(content seam.Content) string {
	parts := make([]string, 0, len(content.Blocks))
	for _, b := range content.Blocks {
		if b.Type == seam.ContentBlockText {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, " ")
}
func preview(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return "(empty)"
	}
	r := []rune(value)
	if len(r) > anchorMaxRunes {
		return string(r[:anchorMaxRunes]) + "."
	}
	return value
}
func hasThinking(t turn) bool { return len(t.blocks) > 0 }
func redactedCount(t turn) int {
	n := 0
	for _, b := range t.blocks {
		if b.redacted {
			n++
		}
	}
	return n
}
func charCount(t turn) int {
	n := 0
	for _, b := range t.blocks {
		if !b.redacted {
			n += utf8.RuneCountInString(b.text)
		}
	}
	return n
}
func matches(t turn, filter string) bool {
	if strings.Contains(strings.ToLower(t.anchor), filter) {
		return true
	}
	for _, b := range t.blocks {
		if !b.redacted && strings.Contains(strings.ToLower(b.text), filter) {
			return true
		}
	}
	return false
}
func unique(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
func redactedPlaceholder(n int) string {
	return fmt.Sprintf("[redacted thinking - provider withheld the reasoning; %d chars of encrypted signature]", n)
}
