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
	m := documentMaterializer{ctx: ctx, reader: attachmentReader(a.imageObjects), log: a.imageLog(req)}
	// Leave 2 MB for metadata and prompts. Framed routes can have both a
	// smaller body and more escaping than a single JSON request.
	bodyBytes, textExpansion := int64(32_000_000), int64(6)
	if route, ok := adapter.(interface{ AttachmentWireLimits() (int64, int64) }); ok {
		bodyBytes, textExpansion = route.AttachmentWireLimits()
	}
	// Each image's separate base64 encoding can add up to four padding bytes.
	wireLeft := max(bodyBytes-2_000_000-4*((imageBytes+2)/3)-4*int64(imageCount), 0)
	inlineLeft, archiveLeft := int64(attachmentInlineBudget), int64(1<<20)
	for _, b := range detachedDocuments(&req) {
		if err := ctx.Err(); err != nil {
			return req, err
		}
		ref, err := contentObjectRef(*b)
		if err != nil {
			return req, &imageRefusal{reason: reasonAttachmentInvalid, err: err}
		}
		form := attachmentDelivery(adapter, req, *b)
		reason := localReasonBudget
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
		case formNative, formText:
			wire := 4 * ((b.Size + 2) / 3)
			if form == formText {
				wire = textExpansion * b.Size
			}
			if b.Size <= inlineLeft && wire <= wireLeft {
				inlineLeft -= b.Size
				wireLeft -= wire
				if form == formNative {
					*b, err = m.nativeBlock(*b, ref)
				} else {
					*b, err = m.textBlock(*b, ref)
				}
				if err != nil {
					return req, err
				}
				continue
			}
		case formLocal:
			reason = localReasonRoute
			if isUnknownBinary(*b) {
				reason = localReasonUnknown
			}
		}
		m.receipt(*b, "local_copy", "reason", reason, "wire_bytes_remaining", wireLeft, "text_expansion", textExpansion)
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
