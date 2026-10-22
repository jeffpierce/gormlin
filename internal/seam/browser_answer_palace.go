package seam

import "context"

// RetainedAnswerSource identifies the exact committed assistant message, never
// the latest message in whichever conversation happens to be selected.
type RetainedAnswerSource struct {
	PrincipalID    string `json:"principal_id"`
	ConversationID string `json:"conversation_id"`
	OperationID    string `json:"operation_id"`
	MessageID      string `json:"message_id"`
}

type PalaceAnswerImport struct {
	Source        RetainedAnswerSource `json:"source"`
	SourceKey     string               `json:"source_key"`
	PayloadDigest string               `json:"payload_digest"`
	Subject       string               `json:"subject"`
	Content       string               `json:"content"`
	ObservedURL   string               `json:"observed_url"`
}

// Receipt is metadata only. Palace owns the record and its private storage.
type PalaceAnswerReceipt struct {
	SourceKey     string `json:"source_key"`
	PayloadDigest string `json:"payload_digest"`
	Database      string `json:"database"`
	MemoryID      int64  `json:"memory_id"`
	ReceiptID     string `json:"receipt_id"`
	SavedAt       string `json:"saved_at"`
	VerifiedAt    string `json:"verified_at"`
}

type PalaceAnswerStore interface {
	Databases(context.Context) ([]PalaceDatabase, string, error)
	ImportAnswer(context.Context, string, PalaceAnswerImport) (PalaceAnswerReceipt, error)
	VerifyAnswer(context.Context, PalaceAnswerReceipt) (PalaceAnswerReceipt, error)
}

type BrowserAnswerPalaceSave struct {
	AnswerID      string               `json:"answer_id"`
	Source        RetainedAnswerSource `json:"source"`
	SourceKey     string               `json:"source_key"`
	PayloadDigest string               `json:"payload_digest"`
	Database      string               `json:"database"`
	State         string               `json:"state"` // unsaved, pending, saved, failed, unavailable
	Receipt       *PalaceAnswerReceipt `json:"receipt,omitempty"`
	ErrorCode     string               `json:"error_code,omitempty"`
	Error         string               `json:"error,omitempty"`
}
