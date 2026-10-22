package gemini

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// failWith ends the reply as a named failure: the typed failure becomes the
// attempt's user-visible message and the failed terminal event carries its
// cause. Text that already streamed stays visible as partial output.
func (d *decoder) failWith(f finishFailure) error {
	model := strings.TrimPrefix(d.binding.VendorModelID, "models/")
	typed := f.typed(model, d.requestID)
	d.out.StopReason = seam.StopReasonError
	if err := d.emit(seam.StreamMessageFailed, nil, nil, &typed.UnderlyingCause); err != nil {
		return err
	}
	d.out.TerminalEventType = seam.StreamMessageFailed
	d.out.Failure = &typed
	return typed
}

func (d *decoder) emit(kind seam.StreamEventType, content *seam.Content, item *string, cause *seam.UnderlyingCause) error {
	ev := seam.StreamEvent{Envelope: d.req.Command.Envelope, StreamID: d.req.StreamID, Sequence: d.sequence, EventType: kind, MessageID: d.req.Command.MessageID, Delta: content, ProviderItemID: item, Terminal: kind.Terminal(), UnderlyingCause: cause}
	ev.CreatedAt = time.Now().UTC()
	ev.SchemaVersion = seam.SchemaStreamEvent
	ev.Redaction = seam.StandardRedaction()
	ev.Envelope.Causal.EmittedBy = string(seam.ModuleProviderGemini)
	ev.Envelope.Causal.MessageID = ev.MessageID
	streamID, sequence := ev.StreamID, ev.Sequence
	ev.Envelope.Causal.StreamID = &streamID
	ev.Envelope.Causal.Sequence = &sequence
	if err := d.sink.Emit(ev); err != nil {
		return err
	}
	d.sequence++
	return nil
}

func (d *decoder) usage(u *wireUsageMetadata) {
	if tier := seam.BoundedObservedServiceTier(u.ServiceTier); tier != "" {
		d.serviceTier = tier
	}
	for name, value := range map[string]*int64{"prompt_token_count": u.PromptTokenCount, "cached_content_token_count": u.CachedContentTokenCount, "candidates_token_count": u.CandidatesTokenCount, "tool_use_prompt_token_count": u.ToolUsePromptTokenCount, "thoughts_token_count": u.ThoughtsTokenCount, "total_token_count": u.TotalTokenCount} {
		if value != nil && *value >= 0 {
			d.facts[name] = *value
		}
	}
	image := int64(0)
	for _, detail := range u.CandidatesTokensDetails {
		if strings.EqualFold(detail.Modality, "IMAGE") && detail.TokenCount != nil && *detail.TokenCount > 0 {
			image += *detail.TokenCount
		}
	}
	if image > 0 {
		d.facts["candidates_image_token_count"] = image
	}
}
