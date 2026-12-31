// Package imageimport admits bounded ephemeral attachment bytes (images, text
// documents and PDFs; the package and its wire schema kept their original
// "image" names) into immutable objects.
package imageimport

import (
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// MaxFileBytes is the largest attachment of any kind (128 MiB: a 200 MP
	// phone JPEG is 30-60 MB). An image is scaled to what a provider takes
	// after upload (internal/imageprep), so it has no smaller limit of its own.
	// The same 128 MiB is objects.MaxAttachmentSize, the Limit of the document
	// store copy below. It stays untyped because internal/fileopen compares it
	// with a byte length.
	MaxFileBytes  = objects.MaxAttachmentSize
	MaxChunkBytes = 256 * 1024
)

// documentStore is the store a non-image attachment (a PDF, a text file, a
// spreadsheet, an archive) is published to and named from. Its Limit is raised
// to objects.MaxAttachmentSize, because the global 32 MiB object bound would
// refuse a composer file this package already accepts. The store is copied
// first: another caller's store is never widened in place, and an existing
// larger Limit is kept. Images keep the global bound, since they are scaled
// before upload.
func documentStore(store *objects.Store) *objects.Store {
	if store == nil {
		return nil
	}
	scoped := *store
	if scoped.Limit < objects.MaxAttachmentSize {
		scoped.Limit = objects.MaxAttachmentSize
	}
	return &scoped
}

// The wire types live in seam so the TypeScript generator can read them.
type (
	Action          = seam.ImageImportAction
	State           = seam.ImageImportState
	AttachmentKind  = seam.ImageImportAttachmentKind
	AttachmentBlock = seam.ImageImportAttachment
	Request         = seam.ImageImportUpload
	Reply           = seam.ImageImportReply
)

const (
	ActionBegin  = seam.ImageImportBegin
	ActionChunk  = seam.ImageImportChunk
	ActionCommit = seam.ImageImportCommit
	ActionStatus = seam.ImageImportStatus
	ActionAbort  = seam.ImageImportAbort

	StateReceiving  = seam.ImageImportReceiving
	StateProcessing = seam.ImageImportProcessing
	StateReady      = seam.ImageImportReady
	StateFailed     = seam.ImageImportFailed
	StateAborted    = seam.ImageImportAborted

	AttachmentImage    = seam.ImageImportImage
	AttachmentDocument = seam.ImageImportDocument
)

type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }
