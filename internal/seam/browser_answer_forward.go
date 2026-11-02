package seam

// BrowserAnswerForward qualifies an ordinary GUI message send. The admission
// step verifies source content and the captured standing route.
type BrowserAnswerForward struct {
	AnswerID              string   `json:"answer_id"`
	StandingRouteID       OpaqueID `json:"standing_route_id"`
	ExpectedRouteRevision int64    `json:"expected_route_revision"`
}

// BrowserAnswerPrimeSendState is whether the answer was durably admitted to
// its destination conversation.
type BrowserAnswerPrimeSendState string

const (
	BrowserAnswerNotSent BrowserAnswerPrimeSendState = "not_sent"
	BrowserAnswerSent    BrowserAnswerPrimeSendState = "sent"
)

type BrowserAnswerPrimePreparation struct {
	Forward BrowserAnswerForward `json:"forward"`
	Target  StandingRoute        `json:"target"`
	Input   Content              `json:"input"`
}

// Sent means durably admitted to the destination conversation, not that its
// provider has replied. OperationState reports that separate lifecycle.
type BrowserAnswerPrimeState struct {
	AnswerID       string                         `json:"answer_id"`
	Source         RetainedAnswerSource           `json:"source"`
	State          BrowserAnswerPrimeSendState    `json:"state"`
	Destination    ConversationCoordinate         `json:"destination"`
	OperationID    OpaqueID                       `json:"operation_id,omitempty"`
	OperationState string                         `json:"operation_state,omitempty"`
	AcceptedAt     string                         `json:"accepted_at,omitempty"`
	Preparation    *BrowserAnswerPrimePreparation `json:"preparation,omitempty"`
}
