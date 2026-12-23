package seam

import "time"

// BrowserObservation is cached native browser state, not an atomic DOM capture
// and not evidence that a particular host command completed. Native IDs remain
// strings because CEF request IDs can exceed JavaScript's safe integer range.
type BrowserObservation struct {
	Revision         uint64 `json:"revision"`
	DocumentRevision uint64 `json:"document_revision"`
	NativeBrowserID  int    `json:"native_browser_id"`
	NativeFrameID    string `json:"native_frame_id,omitempty"`
	NativeRequestID  string `json:"native_request_id,omitempty"`
	NativeEvent      string `json:"native_event,omitempty"`
	RequestStatus    int    `json:"request_status"`
	// Zero means this native phase supplied no HTTP response status.
	HTTPStatus int    `json:"http_status,omitempty"`
	URL        string `json:"url,omitempty"`
	Title      string `json:"title,omitempty"`
	// File is the local file the document at URL was loaded from, links
	// followed at the load; host-side only.
	File string `json:"-"`
	// TitleObserved is false from a new document until that document reports
	// its own title; Title is then empty rather than the previous page's.
	TitleObserved bool      `json:"title_observed"`
	Loading       bool      `json:"loading"`
	ObservedAt    time.Time `json:"observed_at"`
}

// BrowserNavigationReceipt settles only native command dispatch. CEF 126 does
// not supply a host-command token in load callbacks; association stays not_correlated.
type BrowserNavigationReceipt struct {
	OperationID              OpaqueID           `json:"operation_id"`
	ParentOperationID        OpaqueID           `json:"parent_operation_id,omitempty"`
	ToolCallID               string             `json:"tool_call_id,omitempty"`
	OriginKind               string             `json:"origin_kind"`
	OriginID                 string             `json:"origin_id,omitempty"`
	ConfigRevision           ConfigRevision     `json:"config_revision"`
	Action                   string             `json:"action"`
	RequestedURL             string             `json:"requested_url,omitempty"`
	TargetID                 string             `json:"target_id"`
	Generation               uint64             `json:"generation"`
	ExpectedDocumentRevision uint64             `json:"expected_document_revision"`
	Outcome                  string             `json:"outcome"`
	ErrorCode                string             `json:"error_code,omitempty"`
	Error                    string             `json:"error,omitempty"`
	EffectStarted            bool               `json:"effect_started"`
	Completion               string             `json:"completion"`
	Association              string             `json:"association"`
	ObservationWait          string             `json:"observation_wait,omitempty"`
	ObservedState            BrowserObservation `json:"observed_state"`
	IssuedAt                 time.Time          `json:"issued_at"`
	SettledAt                time.Time          `json:"settled_at"`
}
