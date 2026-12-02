package palace

import "strings"

// whiffAckWords are bare acknowledgements and reactions. A prompt made only of
// them says nothing to look up: 'nice' injected six whiffs on c25eb8ffe while
// 'thx' and 'yep' were already declined (isControlPrompt). 'thanks' and 'ok'
// are acknowledgements too, not control words (w2ctx2 delta 3): an
// acknowledgement closes a topic, so it gets no previous-turn whiffs either
// (palacecontext whiff_turn.go), while a control word like 'go ahead' still
// continues the previous turn's.
var whiffAckWords = map[string]struct{}{
	"nice": {}, "great": {}, "awesome": {}, "perfect": {}, "sweet": {}, "cool": {}, "neat": {},
	"excellent": {}, "wonderful": {}, "amazing": {}, "fantastic": {}, "lovely": {}, "brilliant": {},
	"beautiful": {}, "rad": {}, "dope": {}, "sick": {}, "solid": {}, "good": {}, "alright": {},
	"lol": {}, "lmao": {}, "haha": {}, "hah": {}, "heh": {}, "hehe": {}, "hmm": {}, "hm": {},
	"wow": {}, "whoa": {}, "yay": {}, "woo": {}, "woohoo": {}, "noted": {}, "cheers": {}, "ty": {},
	"gg": {}, "bet": {}, "ah": {}, "oh": {}, "ooh": {},
	"thanks": {}, "thank": {}, "thx": {}, "ok": {}, "okay": {},
}

// whiffAckFillers may sit next to an acknowledgement ('very nice', 'great
// job, thanks') without making the prompt a question about anything.
var whiffAckFillers = map[string]struct{}{
	"very": {}, "so": {}, "really": {}, "that's": {}, "thats": {}, "that": {}, "is": {}, "job": {},
	"work": {}, "one": {}, "stuff": {}, "you": {}, "sandy": {}, "much": {},
	"yes": {}, "yeah": {}, "yep": {}, "lgtm": {},
}

// isAcknowledgementPrompt reports a prompt of at most four words, at least one
// an acknowledgement and every other one a filler. s is already lowercased,
// with commas and edge punctuation trimmed (promptEligibleForWhiff).
func isAcknowledgementPrompt(s string) bool {
	words := strings.Fields(s)
	if len(words) == 0 || len(words) > 4 {
		return false
	}
	ack := false
	for _, word := range words {
		word = strings.Trim(word, ".!?;:…'\"")
		if _, ok := whiffAckWords[word]; ok {
			ack = true
			continue
		}
		if _, ok := whiffAckFillers[word]; !ok {
			return false
		}
	}
	return ack
}

// WhiffPromptAcknowledgement reports a prompt the whiff gate declines as a
// bare acknowledgement ('nice', 'thanks', 'ok'), so the turn's caller can skip
// every whiff query for it, the previous turn's included.
func WhiffPromptAcknowledgement(prompt string) bool {
	return promptIneligibleReason(prompt) == WhiffReasonPromptAcknowledgement
}
