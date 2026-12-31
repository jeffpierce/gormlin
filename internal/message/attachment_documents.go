package message

import (
	"fmt"
	"path"
	"strings"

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
// budget cannot hold every attachment, fitting newer ones keep their place and other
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
		if _, err := contentObjectRef(block); err != nil {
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
