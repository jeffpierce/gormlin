package codex

import "github.com/jeffpierce/gormlin/internal/seam"

func (a *Adapter) emitCompletedAssistantItem(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, completed *completedAssistantMessage) error {
	text := completed.text
	if completed.streamed {
		text = ""
	}
	delta := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText,
		ProviderItemID: completed.id, ProviderPhase: completed.phase, Text: text}}}
	itemID := completed.id
	var phase *string
	if completed.phase != "" {
		phase = &completed.phase
	}
	return a.emitWithPhase(sink, seq, messageID, seam.StreamContentDelta, &delta, &itemID, phase)
}
