package message

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Operator file attachments (text files and PDFs) are top-level document
// blocks in a user turn that name an immutable object. They are prepared for
// every provider attempt on a detached copy: a text file becomes a text block
// that names the file (so every provider and every model sees it), and a PDF
// becomes a hydrated document block only where the adapter declares native
// PDF input. Canonical content keeps the object reference.

const (
	reasonAttachmentUnreadable = "attachment_object_unavailable"
	reasonAttachmentInvalid    = "attachment_reference_invalid"
	reasonPDFNotAccepted       = "pdf_input_not_accepted"
	maxAttachmentBytes         = 8 << 20
	maxAttachmentMessageBytes  = 20 << 20
)

// adapterSupportsPDFInput reports an adapter's verified native PDF path.
func adapterSupportsPDFInput(adapter seam.ProviderAdapter) bool {
	capability, ok := adapter.(interface{ SupportsPDFInput() bool })
	return ok && capability.SupportsPDFInput()
}

func isAttachmentDocument(b seam.ContentBlock) bool {
	return b.Type == seam.ContentBlockDocument && strings.HasPrefix(b.URI, objectURIPrefix)
}

func isPDF(b seam.ContentBlock) bool { return b.MediaType == "application/pdf" }

// admitAttachmentDocuments runs at send admission on the newest message: every
// attached file must be a well-formed object reference within the size limits,
// and a PDF must be bound for an adapter that sends it natively. Nothing is
// read here; reading happens per provider attempt.
func admitAttachmentDocuments(content seam.Content, adapter seam.ProviderAdapter) error {
	var total int64
	for _, block := range content.Blocks {
		if !isAttachmentDocument(block) {
			continue
		}
		if len(block.Data) != 0 {
			return &imageRefusal{reason: reasonAttachmentInvalid, err: fmt.Errorf("attachment %q carries inline data", boundedName(block.Filename))}
		}
		if _, err := contentObjectRef(block); err != nil {
			return &imageRefusal{reason: reasonAttachmentInvalid, err: err}
		}
		if block.Size > maxAttachmentBytes {
			return &imageRefusal{reason: reasonImageAttachmentLimit, err: fmt.Errorf("attachment %q is %d bytes, over the %d byte file limit", boundedName(block.Filename), block.Size, maxAttachmentBytes)}
		}
		if total += block.Size; total > maxAttachmentMessageBytes {
			return &imageRefusal{reason: reasonImageAttachmentLimit, err: fmt.Errorf("this message attaches %d bytes of files, over the %d byte message limit", total, maxAttachmentMessageBytes)}
		}
		if isPDF(block) && adapter != nil && !adapterSupportsPDFInput(adapter) {
			return &imageRefusal{reason: reasonPDFNotAccepted, err: fmt.Errorf("attachment %q is a PDF and the selected provider route has no native PDF input", boundedName(block.Filename))}
		}
	}
	return nil
}

func boundedName(name string) string {
	if r := []rune(name); len(r) > 80 {
		return string(r[:80]) + "..."
	}
	return name
}

// materializeAttachmentDocuments returns a detached copy of the request in
// which each user-turn attachment document is ready for this adapter.
//
// Native PDFs ride the request body as base64, so a long history of them is
// bounded: a planning walk sizes them, and the oldest are replaced by a note
// until the rest fit one message's file budget.
func (a *Authority) materializeAttachmentDocuments(ctx context.Context, adapter seam.ProviderAdapter, req seam.DispatchRequest) (seam.DispatchRequest, error) {
	m := &documentMaterializer{ctx: ctx, reader: a.imageObjects, native: adapterSupportsPDFInput(adapter),
		log: a.imageLog(req), planning: true}
	if m.native {
		if _, err := m.request(req); err != nil {
			return req, err
		}
		var kept int64
		for i := len(m.pdfSizes) - 1; i >= 0; i-- {
			if kept += m.pdfSizes[i]; kept > maxAttachmentMessageBytes {
				m.omit = i + 1
				break
			}
		}
	}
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
	reader   ImageObjectReader
	native   bool
	log      *slog.Logger
	planning bool    // size native PDFs only; change nothing
	pdfSizes []int64 // planning: native PDF sizes, oldest first
	omit     int     // the oldest this many native PDFs become notes
	pdfSeen  int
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

func (m *documentMaterializer) block(b seam.ContentBlock) (seam.ContentBlock, error) {
	ref, err := contentObjectRef(b)
	if err != nil {
		return b, &imageRefusal{reason: reasonAttachmentInvalid, err: err}
	}
	if m.planning && !(isPDF(b) && m.native) {
		return b, nil
	}
	if m.planning {
		m.pdfSizes = append(m.pdfSizes, b.Size)
		return b, nil
	}
	if isPDF(b) && m.native {
		m.pdfSeen++
		if m.pdfSeen <= m.omit {
			m.receipt(b, "pdf_omitted_request_budget")
			return seam.ContentBlock{Type: seam.ContentBlockText, Text: fmt.Sprintf(
				"\n[Earlier attached PDF %q (%d bytes) was left out of this request to keep it within size limits.]\n", b.Filename, b.Size)}, nil
		}
	}
	if b.Size > maxAttachmentBytes {
		return b, &imageRefusal{reason: reasonImageAttachmentLimit, err: fmt.Errorf("attachment %q is %d bytes, over the %d byte file limit", boundedName(b.Filename), b.Size, maxAttachmentBytes)}
	}
	if isPDF(b) && !m.native {
		m.receipt(b, "pdf_note")
		return seam.ContentBlock{Type: seam.ContentBlockText, Text: fmt.Sprintf(
			"\n[Attached PDF %q (%d bytes) was not sent: the selected provider route has no native PDF input.]\n", b.Filename, b.Size)}, nil
	}
	if m.reader == nil {
		return b, &imageRefusal{reason: reasonImageStoreUnavailable, err: fmt.Errorf("content object resolver unavailable")}
	}
	data, err := m.reader.Read(m.ctx, objects.Ref{Digest: ref.Digest, MediaType: ref.MediaType, Size: ref.Size})
	if err != nil {
		return b, &imageRefusal{reason: reasonAttachmentUnreadable, err: fmt.Errorf("attachment %s: %w", ref.Digest, err)}
	}
	if int64(len(data)) != b.Size {
		return b, &imageRefusal{reason: reasonAttachmentUnreadable, err: fmt.Errorf("attachment %s is %d bytes, saved size is %d", ref.Digest, len(data), b.Size)}
	}
	if isPDF(b) {
		payload, err := json.Marshal(struct {
			Encoding string `json:"encoding"`
			Data     string `json:"data"`
		}{"base64", base64.StdEncoding.EncodeToString(data)})
		if err != nil {
			return b, err
		}
		m.receipt(b, "native_pdf")
		b.Data = payload
		return b, nil
	}
	m.receipt(b, "text")
	return seam.ContentBlock{Type: seam.ContentBlockText, Text: fmt.Sprintf(
		"\n[Attached file %q (%s, %d bytes)]\n%s\n[End of attached file %q]\n", b.Filename, b.MediaType, b.Size, data, b.Filename)}, nil
}

func (m *documentMaterializer) receipt(b seam.ContentBlock, form string) {
	if m.log == nil {
		return
	}
	m.log.Info("attachment materialized", "filename", boundedName(b.Filename), "media_type", b.MediaType, "bytes", b.Size, "form", form)
}
