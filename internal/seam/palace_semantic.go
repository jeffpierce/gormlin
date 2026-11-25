package seam

import "context"

type PalaceSemanticService interface {
	EmbedMemory(context.Context, PalaceEmbedRequest) (PalaceEmbedReceipt, error)
	SearchMemories(context.Context, PalaceSemanticQuery) (PalaceSemanticPage, error)
}

type PalaceEmbedRequest struct {
	CommandID string `json:"command_id"`
	Database  string `json:"database"`
	MemoryID  int64  `json:"memory_id"`
}

type PalaceEmbeddingProfile struct {
	ConfigRevision uint64 `json:"config_revision"`
	Model          string `json:"model"`
	ModelDigest    string `json:"model_digest"`
	InputScheme    string `json:"input_scheme"`
	Dimensions     int    `json:"dimensions"`
}

type PalaceEmbedReceipt struct {
	// SkipCause is set when no vector was committed: memory_still_changing means
	// an operator embed saw the memory saved again on every attempt; its own
	// queued automatic embedding indexes the newest version.
	SkipCause       string                 `json:"skip_cause,omitempty"`
	CommandID       string                 `json:"command_id"`
	Database        string                 `json:"database"`
	MemoryID        int64                  `json:"memory_id"`
	SourceUpdatedAt string                 `json:"source_updated_at"`
	InputSHA256     string                 `json:"input_sha256"`
	InputBytes      int                    `json:"input_bytes"`
	Profile         PalaceEmbeddingProfile `json:"profile"`
	SavedAt         string                 `json:"saved_at"`
}

type PalaceSemanticQuery struct {
	Database string        `json:"database"`
	Text     string        `json:"text"`
	Archive  PalaceArchive `json:"archive"`
	Limit    int           `json:"limit"`
}

type PalaceSemanticHit struct {
	Memory PalaceMemorySummary `json:"memory"`
	Score  float64             `json:"score"`
}

type PalaceSemanticPage struct {
	Database     string                 `json:"database"`
	Hits         []PalaceSemanticHit    `json:"hits"`
	Eligible     int                    `json:"eligible"`
	Indexed      int                    `json:"indexed"`
	Missing      int                    `json:"missing"`
	Incompatible int                    `json:"incompatible"`
	Profile      PalaceEmbeddingProfile `json:"profile"`
	ObservedAt   string                 `json:"observed_at"`
}
