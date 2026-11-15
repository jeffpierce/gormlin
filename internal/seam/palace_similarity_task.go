package seam

// PalaceSimilarityTaskRequest controls an in-process, cancellable read. Start
// accepts exactly one query. Read observes it; stop requests cancellation;
// release retires a terminal result without changing Palace data.
type PalaceSimilarityTaskRequest struct {
	Action      string                            `json:"action"`
	OperationID string                            `json:"operation_id"`
	Neighbors   *PalaceSimilarityNeighborsRequest `json:"neighbors,omitempty"`
	Stats       *PalaceSimilarityStatsRequest     `json:"stats,omitempty"`
}

// PalaceSimilarityTaskReply is an observation, not a durable result. Terminal
// observations expire after ten minutes or explicit release. A lost observation
// after expiry must be queried again; it is never reported as an empty result.
type PalaceSimilarityTaskReply struct {
	OperationID  string                          `json:"operation_id"`
	State        string                          `json:"state"`
	Neighbors    *PalaceSimilarityNeighborsReply `json:"neighbors,omitempty"`
	Stats        *PalaceSimilarityStatsReply     `json:"stats,omitempty"`
	ErrorCode    string                          `json:"error_code,omitempty"`
	ErrorMessage string                          `json:"error_message,omitempty"`
}
