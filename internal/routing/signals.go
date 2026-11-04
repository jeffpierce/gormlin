package routing

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// LongChars is the message length at or above which the turn wants a deep member.
	LongChars = 4000
	// ShortChars is the length at or below which a plain message wants a quick member.
	ShortChars = 160
)

// Signals are the chooser's only inputs: counts and flags, never message text.
type Signals struct {
	MessageChars  int
	ImageCount    int
	DocumentCount int // documents, audio, resources and links
	// Continuation is true for host-driven turns (a child result, job result or
	// wake) rather than text the operator typed: the conversation is mid tool loop.
	Continuation bool
	// Hint is "deep" or "quick" when the message starts with /deep or /quick.
	Hint string
}

// SignalsFrom reads the signals of one accepted user message.
func SignalsFrom(cmd seam.SendCommand) Signals {
	var s Signals
	first := true
	for _, block := range cmd.Input.Blocks {
		switch block.Type {
		case seam.ContentBlockText:
			s.MessageChars += utf8.RuneCountInString(block.Text)
			if first {
				s.Hint = hintOf(block.Text)
			}
			first = false
		case seam.ContentBlockImage:
			s.ImageCount++
		case seam.ContentBlockDocument, seam.ContentBlockAudio, seam.ContentBlockResource, seam.ContentBlockResourceLink:
			s.DocumentCount++
		}
	}
	s.Continuation = cmd.Origin != nil && cmd.Origin.Work != nil
	return s
}

// hintOf recognizes a leading /deep or /quick as a whole word; the commands are defined in contracts/catalog/slash-commands.v1.json.
func hintOf(text string) string {
	return catalog.SlashRoutingHint(strings.TrimLeftFunc(text, unicode.IsSpace))
}
