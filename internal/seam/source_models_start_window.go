package seam

import "context"

// SourceModelStartWindow says whether one listed model can hold the
// conversation "Open Gormlin" opens before anything is sent to it: the size of
// that conversation's next request (the number the context meter shows)
// against the model's window under the compaction policy, by the same rule
// Auto applies to its candidates. ForcesCompaction true means that request
// alone would make automatic compaction run, so the model cannot hold a
// conversation. Unknown names why the window or the size could not be
// resolved; an unknown model is never reported as too small.
type SourceModelStartWindow struct {
	VendorModelID    string `json:"vendor_model_id"`
	WindowTokens     int64  `json:"window_tokens"`
	UsableTokens     int64  `json:"usable_tokens"`
	StartTokens      int64  `json:"start_tokens"`
	WindowSource     string `json:"window_source,omitempty"`
	ForcesCompaction bool   `json:"forces_compaction"`
	Unknown          string `json:"unknown,omitempty"`
}

// SourceModelStartWindowReader answers SourceModelStartWindow for each exact
// route model, in the order given.
type SourceModelStartWindowReader interface {
	StartWindows(context.Context, []RouteModelIntent) []SourceModelStartWindow
}
