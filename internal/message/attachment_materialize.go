package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
)

// materializeAttachmentDocuments returns a detached copy of the request in
// which each user-turn attachment document is ready for this adapter, and a
// detached history replay that keeps the newest attachments within the inline
// budget.
func (a *Authority) materializeAttachmentDocuments(ctx context.Context, adapter seam.ProviderAdapter, req seam.DispatchRequest) (seam.DispatchRequest, error) {
	return a.materializeAttachmentDocumentsWithImages(ctx, adapter, req, 0, 0)
}

func (a *Authority) materializeAttachmentDocumentsWithImages(ctx context.Context, adapter seam.ProviderAdapter, req seam.DispatchRequest, imageBytes int64, imageCount int) (seam.DispatchRequest, error) {
	reader := a.imageObjects
	if reader != nil {
		// An attachment may be far larger than an image: read it through the
		// store's attachment-scoped copy, never by widening the global limit.
		reader = attachmentReader(reader)
	}
	m := &documentMaterializer{ctx: ctx, reader: reader, base: a.imageObjects, adapter: adapter, req: req,
		log: a.imageLog(req), planning: true}
	if _, err := m.request(req); err != nil {
		return req, err
	}
	// Reserve space for image base64 and archive previews in the strictest
	// provider body limit, with headroom for envelopes and other request data.
	wireLeft := max(int64(30_000_000)-4*((imageBytes+2)/3)-4*int64(imageCount), 0)
	inlineLeft, archiveLeft := int64(attachmentInlineBudget), int64(1<<20)
	m.keep = make([]bool, len(m.sizes))
	for i := len(m.sizes) - 1; i >= 0; i-- {
		if m.forms[i] == formArchive && m.sizes[i] <= archiveLeft && 6*m.sizes[i] <= wireLeft {
			m.keep[i] = true
			archiveLeft -= m.sizes[i]
			wireLeft -= 6 * m.sizes[i]
		}
	}
	for i := len(m.sizes) - 1; i >= 0; i-- {
		size, form := m.sizes[i], m.forms[i]
		if form == formArchive {
			continue
		}
		wire := 4 * ((size + 2) / 3)
		if form == formText {
			wire = 6 * size // worst-case JSON escaping
		}
		if size <= inlineLeft && wire <= wireLeft {
			m.keep[i] = true
			inlineLeft -= size
			wireLeft -= wire
		}
	}
	if m.log != nil {
		m.log.Info("message: attachment request budget planned", "decision_point", "attachment_inline_budget",
			"image_bytes", imageBytes, "image_objects", imageCount, "inline_remaining_bytes", inlineLeft,
			"archive_remaining_bytes", archiveLeft, "wire_remaining_bytes", wireLeft)
	}
	// The materializing walk starts its own ordinal count so the planning
	// order above decides each block the same way.
	m.ordinal = 0
	m.planning = false
	return m.request(req)
}

func (m *documentMaterializer) request(req seam.DispatchRequest) (seam.DispatchRequest, error) {
	req.History.Entries = append([]seam.TranscriptEntry(nil), req.History.Entries...)
	for i := range req.History.Entries {
		e := &req.History.Entries[i]
		if e.WorkingTurns != nil {
			turns, err := m.turns(e.WorkingTurns)
			if err != nil {
				return req, err
			}
			e.WorkingTurns = turns
			continue
		}
		input, err := m.content(e.Input)
		if err != nil {
			return req, err
		}
		e.Input = input
	}
	// The shared budget selects the newest previews across current and replayed turns.
	if req.WorkingTurns != nil {
		turns, err := m.turns(req.WorkingTurns)
		if err != nil {
			return req, err
		}
		req.WorkingTurns = turns
		return req, nil
	}
	input, err := m.content(req.Command.Input)
	if err != nil {
		return req, err
	}
	req.Command.Input = input
	return req, nil
}

type documentMaterializer struct {
	ctx      context.Context
	reader   ImageObjectReader // attachment-scoped store
	base     ImageObjectReader // the unscoped reader, path fallback only
	adapter  seam.ProviderAdapter
	req      seam.DispatchRequest // the original dispatch; its binding decides replay too
	log      *slog.Logger
	planning bool    // size inline candidates only; change nothing
	sizes    []int64 // planning: inline candidate sizes, oldest first
	forms    []attachmentForm
	keep     []bool // independently selected newest-first candidates
	ordinal  int
}

func (m *documentMaterializer) turns(sequence *seam.WorkingTurnSequence) (*seam.WorkingTurnSequence, error) {
	sequence = cloneWorkingTurns(sequence)
	for i := range sequence.Turns {
		if sequence.Turns[i].Role != seam.WorkingTurnUser {
			continue
		}
		content, err := m.content(sequence.Turns[i].Content)
		if err != nil {
			return sequence, err
		}
		sequence.Turns[i].Content = content
	}
	return sequence, nil
}

func (m *documentMaterializer) content(content seam.Content) (seam.Content, error) {
	copied := false
	for i := range content.Blocks {
		if !isAttachmentDocument(content.Blocks[i]) {
			continue
		}
		if !copied {
			content.Blocks = append([]seam.ContentBlock(nil), content.Blocks...)
			copied = true
		}
		block, err := m.block(content.Blocks[i])
		if err != nil {
			return content, err
		}
		content.Blocks[i] = block
	}
	return content, nil
}

// formOf decides a block's route from metadata alone, so the planning and
// materializing walks always agree on the ordinal order.
func (m *documentMaterializer) formOf(b seam.ContentBlock) attachmentForm {
	switch {
	case isZIP(b):
		return formArchive // a model takes no archive bytes; the preview is what it reads
	case isUnknownBinary(b):
		return formLocal
	case isPDF(b):
		if adapterSupportsFileInput(m.adapter, m.req, b) || adapterSupportsPDFInput(m.adapter) {
			return formNative
		}
		return formLocal
	case spreadsheetAttachment(b):
		if adapterSupportsFileInput(m.adapter, m.req, b) {
			return formNative
		}
		return formText
	case textualAttachment(b):
		return formText
	case adapterSupportsFileInput(m.adapter, m.req, b):
		return formNative
	default:
		return formLocal
	}
}

func (m *documentMaterializer) block(b seam.ContentBlock) (seam.ContentBlock, error) {
	ref, err := contentObjectRef(b)
	if err != nil {
		return b, &imageRefusal{reason: reasonAttachmentInvalid, err: err}
	}
	form := m.formOf(b)
	if form == formNative && b.Size > objects.MaxAttachmentSize {
		form = formLocal // the store cannot hold it, so it cannot be read
	}
	ordinal := -1
	if form == formText || form == formNative || form == formArchive {
		ordinal, m.ordinal = m.ordinal, m.ordinal+1
	}
	if m.planning {
		if ordinal >= 0 {
			size := b.Size
			if form == formArchive {
				size = zipPreviewMaxRendered + 4096
			}
			m.sizes = append(m.sizes, size)
			m.forms = append(m.forms, form)
		}
		return b, nil
	}
	if ordinal >= 0 && !m.keep[ordinal] {
		m.receipt(b, "local_copy", "reason", localReasonBudget, "ordinal", ordinal)
		return m.localCopy(b, ref, localReasonBudget), nil
	}
	switch form {
	case formNative:
		return m.nativeBlock(b, ref)
	case formText:
		return m.textBlock(b, ref)
	case formArchive:
		receiptForm, preview := "archive_preview", true
		m.receipt(b, receiptForm, "reason", localReasonArchive, "preview", preview)
		return m.localCopy(b, ref, localReasonArchive), nil
	default:
		reason := localReasonRoute
		if isUnknownBinary(b) {
			reason = localReasonUnknown
		}
		m.receipt(b, "local_copy", "reason", reason)
		return m.localCopy(b, ref, reason), nil
	}
}
