package routecost

import (
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Sources of a pending estimate (routing.PendingInput.Source). Both count the
// outgoing content with contextplan.Estimate, the estimator context compaction
// uses for text that has not been sent (one token per three bytes plus its
// fixed overhead); it is an estimate, never provider-observed usage.
const (
	// PendingSourceMessage: the chat message being sent, its text and
	// attachment blocks as the provider will receive them.
	PendingSourceMessage = "message_estimate:contextplan"
	// PendingSourceTask: a DAG task's own prompt. A task has no conversation
	// history to size from, so its prefix is 0 and this is its whole size.
	PendingSourceTask = "task_prompt_estimate:contextplan:prefix_0"
)

// PendingFromContent estimates the content of a message about to be sent.
func PendingFromContent(content seam.Content) routing.PendingInput {
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: content}}
	return routing.PendingInput{Tokens: contextplan.Estimate(req), Source: PendingSourceMessage}
}

// PendingFromTask estimates a DAG task's prompt text.
func PendingFromTask(text string) routing.PendingInput {
	in := PendingFromContent(seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: text}}})
	in.Source = PendingSourceTask
	return in
}
