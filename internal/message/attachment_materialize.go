package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type documentMaterializer struct {
	ctx    context.Context
	reader ImageObjectReader
	log    *slog.Logger
}

// materializeAttachmentDocuments changes only the detached user blocks. Walk
// newest first so an oversized file cannot displace a file that would fit.
func (a *Authority) materializeAttachmentDocuments(ctx context.Context, adapter seam.ProviderAdapter, req seam.DispatchRequest, imageBytes int64, imageCount int) (seam.DispatchRequest, error) {
	docs := detachedDocuments(&req)
	if len(docs) == 0 {
		return req, nil
	}
	m := documentMaterializer{ctx: ctx, reader: attachmentReader(a.imageObjects), log: a.imageLog(req)}
	bodyBytes, nested := int64(32_000_000), false
	if route, ok := adapter.(interface{ AttachmentWireLimits() (int64, bool) }); ok {
		bodyBytes, nested = route.AttachmentWireLimits()
	}
	wire := attachmentWire{nested: nested, binding: req.Binding}
	textExpansion := int64(6) // Worst case for an unread ZIP preview.
	if nested {
		textExpansion++
	}
	promptBytes := wire.prompt(ctx, req)
	// Each separately encoded image may need its own base64 padding.
	imageWire := 4*((imageBytes+2)/3) + 4*int64(imageCount)
	wireLeft := max(bodyBytes-promptBytes-imageWire, 0)
	inlineLeft, archiveLeft := int64(attachmentInlineBudget), int64(1<<20)
	// Even a failed text candidate costs a read. Bound those reads across the
	// whole replay independently of the bytes actually delivered inline.
	textReadLeft := int64(attachmentInlineBudget)
	for _, b := range docs {
		if err := ctx.Err(); err != nil {
			return req, err
		}
		ref, err := contentObjectRef(*b)
		if err != nil {
			return req, &imageRefusal{reason: reasonAttachmentInvalid, err: err}
		}
		form := attachmentDelivery(adapter, req, *b)
		reason := localReasonBudget
		var textWire int64
		switch form {
		case formArchive:
			// Reserve the full escaped preview plus its note.
			const preview = zipPreviewMaxRendered + 4096
			if preview <= archiveLeft && textExpansion*preview <= wireLeft {
				archiveLeft -= preview
				wireLeft -= textExpansion * preview
				m.receipt(*b, "archive_preview", "reason", localReasonArchive)
				*b = m.localCopy(*b, ref, localReasonArchive)
				continue
			}
		case formNative:
			encoded := 4 * ((b.Size + 2) / 3)
			if b.Size <= inlineLeft && encoded <= wireLeft {
				inlineLeft -= b.Size
				wireLeft -= encoded
				*b, err = m.nativeBlock(*b, ref)
				if err != nil {
					return req, err
				}
				continue
			}
		case formText:
			// A JSON string cannot be shorter than the original UTF-8.
			if b.Size <= min(inlineLeft, wireLeft, textReadLeft) {
				textReadLeft -= b.Size
				candidate, valid, err := m.textBlock(*b, ref)
				if err != nil {
					return req, err
				}
				if !valid {
					reason = localReasonBinary
				} else {
					textWire = wire.text(candidate.Text)
				}
				if valid && textWire <= wireLeft {
					inlineLeft -= b.Size
					wireLeft -= textWire
					m.receipt(*b, "text_verbatim", "escaped_bytes", textWire, "wire_bytes_remaining", wireLeft)
					*b = candidate
					continue
				}
			}
		case formLocal:
			reason = localReasonRoute
			if isUnknownBinary(*b) {
				reason = localReasonUnknown
			}
		}
		m.receipt(*b, "local_copy", "reason", reason, "wire_bytes_remaining", wireLeft,
			"prompt_reserved_bytes", promptBytes, "image_wire_bytes", imageWire,
			"candidate_text_wire_bytes", textWire, "text_read_bytes_remaining", textReadLeft)
		*b = m.localCopy(*b, ref, reason)
	}
	return req, nil
}

// Copy only the slices on the path to a document. A JSON round trip through
// working turns would also copy every hydrated image and tool result.
func detachedDocuments(req *seam.DispatchRequest) []*seam.ContentBlock {
	var docs []*seam.ContentBlock
	collect := func(content *seam.Content) {
		copied := false
		for i := len(content.Blocks) - 1; i >= 0; i-- {
			if !isAttachmentDocument(content.Blocks[i]) {
				continue
			}
			if !copied {
				content.Blocks = append([]seam.ContentBlock(nil), content.Blocks...)
				copied = true
			}
			docs = append(docs, &content.Blocks[i])
		}
	}
	visit := func(input *seam.Content, working **seam.WorkingTurnSequence) {
		if *working == nil {
			collect(input)
			return
		}
		seq := **working
		seq.Turns = append([]seam.WorkingTurn(nil), seq.Turns...)
		*working = &seq
		for i := len(seq.Turns) - 1; i >= 0; i-- {
			if seq.Turns[i].Role == seam.WorkingTurnUser {
				collect(&seq.Turns[i].Content)
			}
		}
	}
	visit(&req.Command.Input, &req.WorkingTurns)
	req.History.Entries = append([]seam.TranscriptEntry(nil), req.History.Entries...)
	for i := len(req.History.Entries) - 1; i >= 0; i-- {
		e := &req.History.Entries[i]
		visit(&e.Input, &e.WorkingTurns)
	}
	return docs
}

func attachmentDelivery(adapter seam.ProviderAdapter, req seam.DispatchRequest, b seam.ContentBlock) attachmentForm {
	switch {
	case isZIP(b):
		return formArchive
	case isUnknownBinary(b):
		return formLocal
	case textualAttachment(b):
		return formText
	case adapterSupportsFileInput(adapter, req, b) || (isPDF(b) && adapterSupportsPDFInput(adapter)):
		return formNative
	case spreadsheetAttachment(b):
		return formText
	default:
		return formLocal
	}
}
