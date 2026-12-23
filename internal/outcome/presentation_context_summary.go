package outcome

// ContextSummaryFailureMessage words a host-side compaction failure from its
// closed cause. It never includes provider response text or transcript data.
func ContextSummaryFailureMessage(reason string, attempts bool) string {
	cause := "context compaction could not produce a complete summary"
	switch reason {
	case "output_cap_exhausted":
		cause = "the provider ended both summary attempts at their output limits; neither truncated response was kept"
	case "retry_window_too_small":
		cause = "the model window could not fit a larger summary output reserve beside the source chunk"
	case "summary_below_floor":
		cause = "the generated summary fell below the minimum size needed for its source"
	case "summary_unusable":
		cause = "the provider returned no usable bounded summary"
	case "summary_request_too_long":
		cause = "the summary request was still too large for the model's context window"
	case "provider_failed":
		cause = "the selected provider did not complete a summary request"
	case "thinking_control_unavailable":
		cause = "the selected model does not expose an off or bounded thinking setting for summaries"
	case "window_too_small":
		cause = "the selected model window is too small to fit a usable summary and its source"
	case "context_not_reduced":
		cause = "the completed summary did not make the provider request smaller"
	case "context_still_too_large":
		cause = "the compacted request still exceeds the usable context window"
	}

	message := "Gormlin could not prepare this conversation because " + cause + ". The conversation request was not sent; your transcript and message are retained. Choose a model with a larger context window, raise this model's context window, or start a new conversation."
	if attempts {
		message += " Summary provider attempts are recorded in Usage."
	}
	return message
}
