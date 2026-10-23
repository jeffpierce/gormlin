package outcome

import (
	"strconv"
	"strings"
)

// SafetyFilterMessage names the provider and the readable filter category
// without blaming the message or recommending a rewrite after a possible
// classifier misfire.
func SafetyFilterMessage(provider, category string) string {
	message := provider + "'s safety filter stopped this reply. Safety filters can misfire; this stop does not mean your message was the problem."
	if readable := readableStopCategory(category); readable != "" {
		// The readable name for the operator, and the vendor's exact code for diagnosis.
		message += " Category: " + readable + " (" + strings.TrimSpace(category) + ")."
	}
	return message
}

func readableStopCategory(category string) string {
	words := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(category)), func(r rune) bool {
		return r == '_' || r == '-' || r == ' ' || r == '\t' || r == '\n'
	})
	for index, word := range words {
		if word != "" {
			words[index] = strings.ToUpper(word[:1]) + word[1:]
		}
	}
	return strings.Join(words, " ")
}

// ProviderStopMessage words a reply the provider ended on purpose before it
// was complete: the model refused (reason "refusal"), the provider's content
// filter stopped it ("content_filter"), or the provider marked it incomplete
// for another reason it named. The reason is the provider's own short code,
// already bounded by the adapter; the sentence never interpolates the refused
// or filtered text, tool names, or tool arguments. textShown says whether any
// reply text reached the transcript before the stop (the host keeps that text
// as partial work). toolCallsNotRun counts the tool calls the stopped reply
// asked for, which Gormlin never runs. Each sentence says what happened and
// what to do.
func ProviderStopMessage(provider, reason string, textShown bool, toolCallsNotRun int) string {
	return providerStopSentence(provider, reason, textShown) + toolCallsNotRunSentence(toolCallsNotRun)
}

func providerStopSentence(provider, reason string, textShown bool) string {
	const retry = " Send the request again; if it stops the same way, choose another model."
	switch reason {
	case "refusal":
		// OpenAI's refusal part is the model declining in its own words, not a
		// classifier stop, so it keeps the model-refusal wording.
		const rephrase = " Rephrase the request, or choose another model."
		if textShown {
			return provider + "'s model refused this request (refusal). Its refusal is shown above." + rephrase
		}
		return provider + "'s model refused this request (refusal) without giving a reason." + rephrase
	case "content_filter":
		message := SafetyFilterMessage(provider, reason)
		if textShown {
			return message + " The partial reply is shown above and is incomplete."
		}
		return message + " No reply text arrived before the stop."
	}
	if textShown {
		return provider + " stopped this reply before it finished (" + reason + "). The text above is incomplete." + retry
	}
	return provider + " stopped this reply before any text arrived (" + reason + ")." + retry
}

func toolCallsNotRunSentence(count int) string {
	switch {
	case count <= 0:
		return ""
	case count == 1:
		return " The tool call in this reply was not run."
	}
	return " The " + strconv.Itoa(count) + " tool calls in this reply were not run."
}
