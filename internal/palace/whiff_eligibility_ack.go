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

// whiffAssentWords say 'go on' rather than 'done' (Prime, w2ctx2 retry: an
// acknowledgement is thanks/thank you/thx/ok/okay alone; 'yes', 'perfect',
// 'yes, perfect' are assent to continue). 'Yes, perfect.' and 'okay, yes'
// read as acknowledgements on e1029702a and lost the previous turn's whiffs
// that 'Yes, do it.' got.
var whiffAssentWords = map[string]struct{}{"yes": {}, "yeah": {}, "yep": {}, "yup": {}, "sure": {}, "perfect": {}}

// whiffThanksWords close a topic even beside 'perfect' ('perfect, thanks',
// 'ok perfect thanks'), but not beside any other assent word: 'thanks, yes'
// is still a follow-up (Prime, w2ctx2 a3).
var whiffThanksWords = map[string]struct{}{"thanks": {}, "thank": {}, "thx": {}, "ty": {}}

// WhiffPromptAcknowledgement reports a prompt the whiff gate declines as a
// bare acknowledgement ('nice', 'thanks', 'ok') that also carries no assent
// (or only 'perfect' beside a thanks word: 'perfect, thanks'),
// so the turn's caller can skip every whiff query for it, the previous
// turn's included. An assenting one ('Yes, perfect.') still gets no own
// whiff from the gate, but is a follow-up: the previous turn's query runs.
func WhiffPromptAcknowledgement(prompt string) bool {
	if promptIneligibleReason(prompt) != WhiffReasonPromptAcknowledgement {
		return false
	}
	thanks, assent := false, false
	for _, word := range strings.Fields(strings.ToLower(strings.ReplaceAll(prompt, ",", " "))) {
		word = strings.Trim(word, ".!?;:…'\"")
		if _, ok := whiffThanksWords[word]; ok {
			thanks = true
		}
		if _, ok := whiffAssentWords[word]; !ok {
			continue
		}
		if word != "perfect" {
			return false
		}
		assent = true
	}
	return !assent || thanks
}
