package seam

const SchemaImageImport = "gormlin.image.import.v1"

// ImageImportAction is the closed set of import operations the page may request.
type ImageImportAction string

const (
	ImageImportBegin  ImageImportAction = "begin"
	ImageImportChunk  ImageImportAction = "chunk"
	ImageImportCommit ImageImportAction = "commit"
	ImageImportStatus ImageImportAction = "status"
	ImageImportAbort  ImageImportAction = "abort"
)

// ImageImportState is where one import upload stands.
type ImageImportState string

const (
	ImageImportReceiving  ImageImportState = "receiving"
	ImageImportProcessing ImageImportState = "processing"
	ImageImportReady      ImageImportState = "ready"
	ImageImportFailed     ImageImportState = "failed"
	ImageImportAborted    ImageImportState = "aborted"
)

// ImageImportAttachmentKind is the kind of stored block an import produced.
type ImageImportAttachmentKind string

const (
	ImageImportImage    ImageImportAttachmentKind = "image"
	ImageImportDocument ImageImportAttachmentKind = "document"
)

// ImageImportAttachment is the stored object an import produced: an image block, or
// a document block for a text file or PDF.
type ImageImportAttachment struct {
	Type      ImageImportAttachmentKind `json:"type"`
	URI       string                    `json:"uri"`
	MediaType string                    `json:"media_type"`
	Size      int64                     `json:"size"`
	Filename  string                    `json:"filename"`
}

// ImageImportUpload is one upload step as the importer sees it.
type ImageImportUpload struct {
	Action    ImageImportAction `json:"action"`
	RequestID string            `json:"request_id,omitempty"`
	UploadID  string            `json:"upload_id,omitempty"`
	DraftID   string            `json:"draft_id"`
	Filename  string            `json:"filename,omitempty"`
	Size      int64             `json:"size,omitempty"`
	Offset    int64             `json:"offset,omitempty"`
	Data      string            `json:"data,omitempty"`
}

// ImageImportReply is the state of one upload after a step.
type ImageImportReply struct {
	UploadID string           `json:"upload_id"`
	State    ImageImportState `json:"state"`
	Offset   int64            `json:"offset"`
	// Attachment is the canonical block for the stored object: an image
	// block for pictures, a document block for text and PDF files.
	Attachment *ImageImportAttachment `json:"attachment,omitempty"`
	Width      int                    `json:"width,omitempty"`
	Height     int                    `json:"height,omitempty"`
	ErrorCode  string                 `json:"error_code,omitempty"`
	Error      string                 `json:"error,omitempty"`
}

// ImageImportRequest is one import step: the upload fields plus the exact
// page, draft and conversation attachment it belongs to.
type ImageImportRequest struct {
	ImageImportUpload
	PageToken          string   `json:"page_token"`
	ConversationID     OpaqueID `json:"conversation_id"`
	AttachmentID       OpaqueID `json:"attachment_id"`
	AttachmentRevision int64    `json:"attachment_revision"`
}
