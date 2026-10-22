package seam

// ToolResultArtifactRef identifies complete retained bytes by immutable digest.
// It is not an arbitrary filesystem path or a remotely supplied fetch URL.
type ToolResultArtifactRef struct {
	URI       string `json:"uri"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
}

type ToolResultReadRequest struct {
	Artifact    ToolResultArtifactRef `json:"artifact"`
	OffsetBytes int64                 `json:"offset_bytes"`
	MaxBytes    int                   `json:"max_bytes"`
}

type ToolResultReadReply struct {
	Artifact      ToolResultArtifactRef `json:"artifact"`
	Text          string                `json:"text"`
	OffsetBytes   int64                 `json:"offset_bytes"`
	ReturnedBytes int                   `json:"returned_bytes"`
	NextOffset    int64                 `json:"next_offset"`
	Complete      bool                  `json:"complete"`
	UntrustedData bool                  `json:"untrusted_data"`
}
