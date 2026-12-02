package seam

import (
	"strings"
	"unicode/utf8"
)

// Previous-turn sources: the last committed user/assistant pair, or the
// controlled-compaction handoff the conversation continues from.
const (
	PalacePreviousSourceTurn    = "previous_turn"
	PalacePreviousSourceHandoff = "handoff"
)

// PalacePreviousTurnMaxBytes bounds the previous-turn text a whiff adds to
// its query; palacePreviousAssistantMaxBytes is the assistant reply's share,
// and the user message gets what the reply leaves.
const (
	PalacePreviousTurnMaxBytes      = 4096
	palacePreviousAssistantMaxBytes = 3072
)

// PalacePreviousTurn is the turn before the current one, as plain text the
// message owner already holds (the loaded history, or the handoff after a
// compaction). Short follow-ups such as "I like Option C" carry no topic of
// their own; the whiff uses this as an extra query. It is never rendered to
// the model and never logged.
type PalacePreviousTurn struct {
	Source    string
	User      string
	Assistant string
}

// QueryText is the bounded text the whiff searches with: the head of the
// user message, a newline, then the tail of the assistant reply (where
// options and questions usually sit). It is at most PalacePreviousTurnMaxBytes,
// cut on rune boundaries; the reply takes at most
// palacePreviousAssistantMaxBytes and the message the rest. Empty when there
// was no previous turn. (One query: tools/whiffeval found separate message
// and reply queries no better and twice the cost.)
func (p PalacePreviousTurn) QueryText() string {
	assistant := tailRunes(strings.TrimSpace(p.Assistant), palacePreviousAssistantMaxBytes)
	room := PalacePreviousTurnMaxBytes - len(assistant)
	if assistant != "" {
		room-- // the joining newline
	}
	user := headRunes(strings.TrimSpace(p.User), room)
	switch {
	case user == "":
		return assistant
	case assistant == "":
		return user
	}
	return user + "\n" + assistant
}

func headRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func tailRunes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := len(text) - limit
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return text[cut:]
}
