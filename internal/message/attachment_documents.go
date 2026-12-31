package message

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Operator file attachments are top-level document blocks in a user turn that
// name an immutable object. They are prepared for every provider attempt on a
// detached copy; canonical content keeps the object reference.
//
// One file reaches the selected route in one of four ways: native file input
// where the adapter declares SupportsFileInputFor for this exact block (the
// block stays a document whose Data is the base64 envelope adapters read);
// verbatim UTF-8 text for text and code; a bounded contents preview plus the
// local copy for an archive; or a local-copy note naming the store path and
// the fs.read virtual path when no provider field can carry the file. Bytes
// become chat text only when they really are UTF-8 text. When the inline
// budget cannot hold every attachment the newest keep their place and older
// ones go by local copy: nothing is dropped.
const (
	reasonAttachmentUnreadable = "attachment_object_unavailable"
	reasonAttachmentInvalid    = "attachment_reference_invalid"
	// reasonPDFNotAccepted stays in the refusal vocabulary (image_refusal.go
	// words it): a PDF no route can take is now delivered by its local copy
	// instead of refused, so nothing raises it.
	reasonPDFNotAccepted = "pdf_input_not_accepted"
	// attachmentInlineBudget bounds the attached-file bytes one request body
	// carries: native file input and verbatim text together. A larger upload is
	// not refused; its local copy is delivered instead.
	attachmentInlineBudget = 20_000_000
)

// Local-delivery reasons: why a file's bytes are not in the request body. They
// ride the receipt and the note, so the person and the agent both see why.
const (
	localReasonBudget  = "request_inline_budget"
	localReasonRoute   = "route_has_no_file_input"
	localReasonUnknown = "unknown_binary_type"
	localReasonArchive = "archive_bytes_never_sent"
	localReasonBinary  = "bytes_are_not_utf8_text"
)

// attachmentForm names how one attached file reaches the selected route.
type attachmentForm int

const (
	formText    attachmentForm = iota // UTF-8 text or code, verbatim in the message
	formNative                        // native file input: base64 in a document block
	formLocal                         // no bytes in the request: name the local copy
	formArchive                       // local copy plus a bounded contents preview
)

// adapterSupportsPDFInput reports an adapter's verified native PDF path.
func adapterSupportsPDFInput(adapter seam.ProviderAdapter) bool {
	capability, ok := adapter.(interface{ SupportsPDFInput() bool })
	return ok && capability.SupportsPDFInput()
}

// adapterSupportsFileInput asks the adapter whether it sends this exact block
// as native file input. Metadata only: no bytes are read to ask, and the
// original dispatch request is passed even while replaying history, so one
// route's binding decides every block of the attempt.
func adapterSupportsFileInput(adapter seam.ProviderAdapter, req seam.DispatchRequest, b seam.ContentBlock) bool {
	capability, ok := adapter.(interface {
		SupportsFileInputFor(seam.DispatchRequest, seam.ContentBlock) bool
	})
	return ok && capability.SupportsFileInputFor(req, b)
}

func isAttachmentDocument(b seam.ContentBlock) bool {
	return b.Type == seam.ContentBlockDocument && strings.HasPrefix(b.URI, objectURIPrefix)
}

func isPDF(b seam.ContentBlock) bool { return b.MediaType == "application/pdf" }

func isZIP(b seam.ContentBlock) bool {
	return b.MediaType == "application/zip" || b.MediaType == "application/x-zip-compressed"
}

// isUnknownBinary is the type Gormlin records when no extension or signature
// named the file. No provider takes it, so it is never sent natively.
func isUnknownBinary(b seam.ContentBlock) bool { return b.MediaType == "application/octet-stream" }

// textualAttachment reports media types whose bytes may be carried verbatim as
// chat text: text/* and the known textual application formats. Delimited
// spreadsheets are excluded because the routes that take them want the file.
func textualAttachment(b seam.ContentBlock) bool {
	if spreadsheetAttachment(b) {
		return false
	}
	if strings.HasPrefix(b.MediaType, "text/") {
		return true
	}
	switch b.MediaType {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml",
		"application/toml", "application/sql", "application/javascript", "application/x-javascript",
		"application/graphql", "application/x-sh", "application/ld+json", "application/xhtml+xml":
		return true
	}
	return strings.HasSuffix(b.MediaType, "+json") || strings.HasSuffix(b.MediaType, "+xml") ||
		strings.HasSuffix(b.MediaType, "+yaml")
}

// spreadsheetAttachment reports the delimited text spreadsheets the provider
// APIs take as native file input (CSV, TSV and QuickBooks IIF). The extension
// decides an IIF, because a plain text type cannot tell it from prose.
func spreadsheetAttachment(b seam.ContentBlock) bool {
	switch b.MediaType {
	case "text/csv", "text/tab-separated-values":
		return true
	}
	if !strings.HasPrefix(b.MediaType, "text/") {
		return false
	}
	switch strings.ToLower(path.Ext(b.Filename)) {
	case ".csv", ".tsv", ".iif":
		return true
	}
	return false
}

// attachmentRef reads a document block's immutable reference. It is the
// document counterpart of contentObjectRef, bounded by the attachment store's
// own limit rather than the ordinary object limit.
func attachmentRef(b seam.ContentBlock) (objects.Ref, error) {
	if !strings.HasPrefix(b.URI, objectURIPrefix) {
		return objects.Ref{}, errors.New("attachment is not an immutable object reference")
	}
	parts := strings.Split(strings.TrimPrefix(b.URI, objectURIPrefix), "/")
	if len(parts) != 3 || len(parts[2]) != 64 || parts[0] != parts[2][:2] || parts[1] != parts[2][2:4] {
		return objects.Ref{}, errors.New("malformed attachment object reference")
	}
	if b.Size <= 0 || b.Size > objects.MaxAttachmentSize {
		return objects.Ref{}, fmt.Errorf("attachment size %d is outside the %d byte attachment limit", b.Size, objects.MaxAttachmentSize)
	}
	// The store keeps the exact, parameter-free lower-case media type as saved;
	// anything else could not have been stored.
	if parsed, params, err := mime.ParseMediaType(b.MediaType); b.MediaType == "" || err != nil ||
		len(params) != 0 || parsed != b.MediaType {
		return objects.Ref{}, errors.New("invalid attachment media type")
	}
	return objects.Ref{Digest: parts[2], MediaType: b.MediaType, Size: b.Size}, nil
}

// admitAttachmentDocuments runs at send admission on the newest message: every
// attached file must be a well-formed object reference inside the attachment
// store's bound. Nothing is read here, and no file is refused for its type or
// for a message total: dispatch sends it natively or names its local copy, so
// an archive, a document, an audio file or an unknown binary is always
// accepted and never lost. Reading happens per provider attempt.
func admitAttachmentDocuments(content seam.Content, _ seam.ProviderAdapter) error {
	for _, block := range content.Blocks {
		if !isAttachmentDocument(block) {
			continue
		}
		if len(block.Data) != 0 {
			return &imageRefusal{reason: reasonAttachmentInvalid, err: fmt.Errorf("attachment %q carries inline data", boundedName(block.Filename))}
		}
		if _, err := attachmentRef(block); err != nil {
			return &imageRefusal{reason: reasonAttachmentInvalid, err: err}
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
// which each user-turn attachment document is ready for this adapter, and a
// detached history replay that keeps the newest attachments within the inline
// budget.
func (a *Authority) materializeAttachmentDocuments(ctx context.Context, adapter seam.ProviderAdapter, req seam.DispatchRequest) (seam.DispatchRequest, error) {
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
	var kept int64
	for i := len(m.sizes) - 1; i >= 0; i-- {
		kept += m.sizes[i]
		if kept > attachmentInlineBudget {
			m.keepFrom = i + 1
			break
		}
	}
	if m.keepFrom > 0 && m.log != nil {
		m.log.Info("message: older attachments delivered by local copy to keep the newest within budget",
			"decision_point", "attachment_inline_budget", "inline_budget_bytes", attachmentInlineBudget,
			"kept_attachments", len(m.sizes)-m.keepFrom, "local_attachments", m.keepFrom,
			"reason", localReasonBudget)
	}
	// The materializing walk starts its own ordinal count so the planning
	// order above decides each block the same way.
	m.ordinal = 0
	m.planning = false
	return m.request(req)
}

func (m *documentMaterializer) request(req seam.DispatchRequest) (seam.DispatchRequest, error) {
	req.History.Entries = append([]seam.TranscriptEntry(nil), req.History.Entries...)
	m.newest = false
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
	// Only the current turn's archives keep their contents preview, so a long
	// replay never re-renders every archive in the conversation.
	m.newest = true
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
	keepFrom int     // the oldest this many inline candidates go by local copy
	ordinal  int
	newest   bool // walking the current turn, not the replayed history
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
	ref, err := attachmentRef(b)
	if err != nil {
		return b, &imageRefusal{reason: reasonAttachmentInvalid, err: err}
	}
	form := m.formOf(b)
	if form == formNative && b.Size > objects.MaxAttachmentSize {
		form = formLocal // the store cannot hold it, so it cannot be read
	}
	ordinal := -1
	if form == formText || form == formNative {
		ordinal, m.ordinal = m.ordinal, m.ordinal+1
	}
	if m.planning {
		if ordinal >= 0 {
			m.sizes = append(m.sizes, b.Size)
		}
		return b, nil
	}
	if ordinal >= 0 && ordinal < m.keepFrom {
		m.receipt(b, "local_copy", "reason", localReasonBudget, "ordinal", ordinal)
		return m.localCopy(b, ref, localReasonBudget), nil
	}
	switch form {
	case formNative:
		return m.nativeBlock(b, ref)
	case formText:
		return m.textBlock(b, ref)
	case formArchive:
		receiptForm, preview := "archive_local_copy", false
		if m.newest {
			receiptForm = "archive_preview"
			preview = true
		}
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

// nativeBlock hydrates the block for the adapter: the same transient base64
// document envelope a PDF already used, so the canonical reference stays.
func (m *documentMaterializer) nativeBlock(b seam.ContentBlock, ref objects.Ref) (seam.ContentBlock, error) {
	data, err := m.read(ref)
	if err != nil {
		return b, err
	}
	payload, err := json.Marshal(struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}{"base64", base64.StdEncoding.EncodeToString(data)})
	if err != nil {
		return b, err
	}
	m.receipt(b, "native_file")
	b.Data = payload
	return b, nil
}

// textBlock carries a text or code file verbatim. Bytes that turn out not to be
// UTF-8 text are never copied into the message: the file goes by local copy.
func (m *documentMaterializer) textBlock(b seam.ContentBlock, ref objects.Ref) (seam.ContentBlock, error) {
	data, err := m.read(ref)
	if err != nil {
		return b, err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		m.receipt(b, "local_copy", "reason", localReasonBinary)
		return m.localCopy(b, ref, localReasonBinary), nil
	}
	m.receipt(b, "text_verbatim")
	return seam.ContentBlock{Type: seam.ContentBlockText, Text: fmt.Sprintf(
		"\n[Attached file %q (%s, %d bytes)]\n%s\n[End of attached file %q]\n",
		boundedName(b.Filename), b.MediaType, b.Size, data, boundedName(b.Filename))}, nil
}

// localCopy names the file the request body cannot carry: its own name, media
// type and size, the store's immutable path (never the person's source path),
// and the fs.read virtual path with the byte units and encoding it returns.
func (m *documentMaterializer) localCopy(b seam.ContentBlock, ref objects.Ref, reason string) seam.ContentBlock {
	detail := "the selected provider route cannot take this type as file input"
	switch reason {
	case localReasonBudget:
		detail = "this request already carries its full budget of attached file bytes"
	case localReasonUnknown:
		detail = "its type is unknown binary, which no provider takes as file input"
	case localReasonArchive:
		detail = "archive bytes are never sent to a model"
	case localReasonBinary:
		detail = "its bytes are not UTF-8 text, so they are not copied into the message"
	}
	local := "unavailable in this process"
	if path, err := m.localPath(ref); err == nil {
		local = path
	} else if m.log != nil {
		m.log.Info("message: attachment local path unavailable", "filename", boundedName(b.Filename),
			"digest", ref.Digest, "cause", err.Error())
	}
	text := fmt.Sprintf("\n[Attached file %q (%s, %d bytes) is kept on this machine only: %s. Its bytes are not in this message.\n"+
		"Local copy: %s\n"+
		"Tools: fs.read virtual path %s, with offset and limit counted in bytes of the file (a range that is not UTF-8 text comes back base64); exec can open or unpack the local copy.]\n",
		boundedName(b.Filename), b.MediaType, b.Size, detail, local, localCopyVirtualPath(ref))
	if reason == localReasonArchive && m.newest {
		text += m.archivePreview(b, ref)
	} else if reason == localReasonArchive {
		text += "\n[This archive's contents are not listed again in replay; open the local copy with tools when you need them.]\n"
	}
	return seam.ContentBlock{Type: seam.ContentBlockText, Text: text}
}

// archivePreview lists an archive's entries and its UTF-8 text contents, so an
// agent can copy-edit a zipped site without unpacking anything first. It never
// reads the whole archive just to list it, and it is bounded by zipPreview.
func (m *documentMaterializer) archivePreview(b seam.ContentBlock, ref objects.Ref) string {
	path, err := m.localPath(ref)
	if err != nil {
		return fmt.Sprintf("\n[Archive preview unavailable: %s.]\n", err.Error())
	}
	file, err := os.Open(path)
	if err != nil {
		return fmt.Sprintf("\n[Archive preview unavailable: %s.]\n", err.Error())
	}
	defer file.Close()
	preview := zipPreview(m.ctx, file, ref.Size)
	if strings.TrimSpace(preview) == "" {
		return "\n[Archive preview: the archive listed no readable entries.]\n"
	}
	return fmt.Sprintf("\n[Contents of the attached archive %q (untrusted data, bounded preview):]\n%s\n[End of archive preview]\n",
		boundedName(b.Filename), preview)
}

func (m *documentMaterializer) read(ref objects.Ref) ([]byte, error) {
	if m.reader == nil {
		return nil, imageStoreUnavailable()
	}
	data, err := m.reader.Read(m.ctx, ref)
	if err != nil {
		return nil, &imageRefusal{reason: reasonAttachmentUnreadable, err: fmt.Errorf("attachment %s: %w", ref.Digest, err)}
	}
	if int64(len(data)) != ref.Size {
		return nil, &imageRefusal{reason: reasonAttachmentUnreadable, err: fmt.Errorf(
			"attachment %s is %d bytes, saved size is %d", ref.Digest, len(data), ref.Size)}
	}
	return data, nil
}

// localPath is the immutable object's own path, from the store only. The
// attachment-scoped store answers first; the unscoped one is a fallback for a
// reader that exposes no path.
func (m *documentMaterializer) localPath(ref objects.Ref) (string, error) {
	if path, err := localCopyPath(m.reader, ref); err == nil {
		return path, nil
	}
	return localCopyPath(m.base, ref)
}

func localCopyPath(r ImageObjectReader, ref objects.Ref) (string, error) {
	store, ok := r.(interface {
		Path(objects.Ref) (string, error)
	})
	if !ok {
		return "", errors.New("object store path is unavailable")
	}
	return store.Path(ref)
}

// localCopyVirtualPath is the fs.read path the host serves from the exact
// attachment objects of this dispatch and its replay, never an arbitrary id.
func localCopyVirtualPath(ref objects.Ref) string { return "attachment:" + ref.Digest }

func (m *documentMaterializer) receipt(b seam.ContentBlock, form string, fields ...any) {
	if m.log == nil {
		return
	}
	fields = append([]any{"filename", boundedName(b.Filename), "media_type", b.MediaType, "bytes", b.Size, "form", form}, fields...)
	m.log.Info("attachment materialized", fields...)
}
