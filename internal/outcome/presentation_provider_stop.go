package outcome

import "strconv"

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
	const rephrase = " Rephrase the request, or choose another model."
	const retry = " Send the request again; if it stops the same way, choose another model."
	switch reason {
	case "refusal":
		if textShown {
			return provider + "'s model refused this request (refusal). Its refusal is shown above." + rephrase
		}
		return provider + "'s model refused this request (refusal) without giving a reason." + rephrase
	case "content_filter":
		if textShown {
			return provider + "'s content filter stopped this reply (content_filter). The text above is what arrived before the stop; the reply is incomplete." + rephrase
		}
		return provider + "'s content filter blocked this reply (content_filter) before any text arrived." + rephrase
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
