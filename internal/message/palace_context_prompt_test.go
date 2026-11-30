package message

// palace_context_prompt_test.go — the automatic Palace excerpt is bounded, and
// its cut never lands inside a credential-shaped span, so Palace sees each
// synthetic credential whole or not at all and can protect its terms from
// diagnostics. Every credential here is synthetic.

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func promptCommand(texts ...string) seam.SendCommand {
	var cmd seam.SendCommand
	for _, text := range texts {
		cmd.Input.Blocks = append(cmd.Input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: text})
	}
	return cmd
}

func palaceHumanPromptBounded1(cmd seam.SendCommand) (string, bool) {
	text, truncated, _ := palaceHumanPromptBounded(cmd)
	return text, truncated
}

func TestPalacePromptExcerptKeepsItsBound(t *testing.T) {
	if got, truncated := palaceHumanPromptBounded1(promptCommand("short", "prompt")); got != "short\nprompt\n" || truncated {
		t.Fatalf("short prompt = %q (truncated %v)", got, truncated)
	}
	long := strings.Repeat("orchard ", 2000)
	got, truncated := palaceHumanPromptBounded1(promptCommand(long))
	if !truncated || got != long[:palacePromptLimit] {
		t.Fatalf("long prompt: %d bytes, truncated %v; want the first %d", len(got), truncated, palacePromptLimit)
	}
	wide := strings.Repeat("あ", 5000) // 3 bytes each: the cut is on a rune boundary, then the newline
	if got, _ := palaceHumanPromptBounded1(promptCommand(wide)); len(got) != palacePromptLimit-palacePromptLimit%3+1 {
		t.Fatalf("multibyte prompt cut at %d bytes", len(got))
	}
}

func TestPalacePromptCutNeverSplitsACredential(t *testing.T) {
	// Each credential with its label: a label is not secret, and diag keeps it.
	for _, c := range []struct{ label, secret string }{
		{"", "sk-ant-api03-Vx7Kq9Lm2Np4Rs6Tu8Wy0Za1Bc3De5Fg7Hj9KlQuokka"},
		{"password=", "password=Grüße-Geheimnis-ß42Wombat"},
		{"Authorization: Bearer ", "Authorization: Bearer zeppelin.marmot-Δelta9"},
		{`password="`, `password="Ochre-Gerbil-ζeta9"`},
		{`{"api_key":"`, `{"api_key":"Ünïcode-Tapir-77"}`},
	} {
		for back := 1; back < len(c.secret); back++ {
			at := palacePromptLimit - back
			input := strings.Repeat("o", at-1) + " " + c.secret + " and the pump"
			got, truncated := palaceHumanPromptBounded1(promptCommand(input))
			got = strings.TrimSuffix(got, "\n")
			if !truncated || len(got) > palacePromptLimit || !strings.HasPrefix(input, got) {
				t.Fatalf("cut %d into %.12q: %d bytes, truncated %v", back, c.secret, len(got), truncated)
			}
			// What of the credential's value reached the excerpt must still read
			// as a credential there: every byte of it is one diag masks.
			masked, _ := diag.RedactTextPreservingLength(got)
			for i := at + len(c.label); i < len(got); i++ {
				if masked[i] == got[i] && got[i] != '"' && got[i] != '}' {
					t.Fatalf("cut %d into %.12q left %q, unrecognised from byte %d", back, c.secret, got[at:], i-at)
				}
			}
		}
	}
	// A credential wholly inside the bound stays, so recall still matches it.
	input := "rotate " + "sk-ant-api03-Vx7Kq9Lm2Np4Rs6Tu8Wy0Za1Bc3De5Fg7Hj9KlQuokka " + strings.Repeat("o", palacePromptLimit)
	if got, _ := palaceHumanPromptBounded1(promptCommand(input)); !strings.Contains(got, "Quokka") || len(got) != palacePromptLimit {
		t.Fatalf("a credential inside the bound was dropped or the cut moved: %d bytes", len(got))
	}
}
