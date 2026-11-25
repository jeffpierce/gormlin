// Package imageimport admits bounded ephemeral attachment bytes (images, text
// documents and PDFs; the package and its wire schema kept their original
// "image" names) into immutable objects.
package imageimport

import "github.com/jeffpierce/gormlin/internal/seam"

const (
	// MaxFileBytes is the largest attachment of any kind (32 MiB, what the big
	// chat apps take). An image of any size is scaled to what a provider takes
	// after upload (internal/imageprep), so it has no smaller limit of its own.
	MaxFileBytes  = 32 << 20
	MaxChunkBytes = 256 * 1024
)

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
