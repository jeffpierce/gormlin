package openai

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// assistantImage carries one image the assistant produced earlier as the
// shared text note in the visible assistant text, so the model still knows
// what it made. Neither endpoint accepts an image in assistant content, and
// the Responses image_generation_call item is not sent back: OpenAI answers
// HTTP 400 "image_generation_call cannot be used as input for this
// organization due to Zero Data Retention" for an organization with that
// setting (seen 2026-11-11), after which no message in the conversation is
// delivered. Cost: the model is told what the image was, and does not get its
// pixels back, so it cannot look at or edit that image again on this route.
func (b *requestBuilder) assistantImage(block seam.ContentBlock, current *wireMessage) {
	b.replay.imageNotes++
	current.Content += provider.GeneratedMediaNote(block)
}

// logImageReplay records, once per dispatch on the wire, how many earlier
// model-produced images were carried as notes. Counts only.
func (a *Adapter) logImageReplay(ctx context.Context, req seam.DispatchRequest, r reasoningReplay) {
	if r.imageNotes == 0 {
		return
	}
	a.log.InfoContext(ctx, "openai history carried earlier generated images", "operation_id", req.Command.OperationID,
		"trace_id", req.Command.TraceID, "account_id", req.Binding.AccountID, "vendor_model_id", req.Binding.VendorModelID,
		"decision_point", "generated_image_replay", "sent_as_text_note", r.imageNotes)
}
