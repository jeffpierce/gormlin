package seam

import "context"

// WorkerControlInspection distinguishes a child admission identity from an
// accepted provider operation. RetainedActive is a ledger fact, not liveness.
// Target is present only for the exact requested accepted operation while its
// host control registration can currently be qualified.
type WorkerControlInspection struct {
	RequestedOperationID OpaqueID                   `json:"requested_operation_id"`
	IdentityKind         string                     `json:"identity_kind"`
	WorkOriginID         OpaqueID                   `json:"work_origin_id,omitempty"`
	OriginOperationID    OpaqueID                   `json:"origin_operation_id,omitempty"`
	AcceptedOperationID  OpaqueID                   `json:"accepted_operation_id,omitempty"`
	AcceptedCommandID    OpaqueID                   `json:"accepted_command_id,omitempty"`
	AcceptedReceiptID    OpaqueID                   `json:"accepted_receipt_id,omitempty"`
	Conversation         ConversationCoordinate     `json:"conversation"`
	State                string                     `json:"state"`
	RetainedActive       bool                       `json:"retained_active"`
	ResultAvailable      bool                       `json:"result_available"`
	Outcome              Outcome                    `json:"outcome,omitempty"`
	Live                 bool                       `json:"live"`
	Reason               string                     `json:"reason"`
	Target               *LiveControlTarget         `json:"target,omitempty"`
	LiveFailure          *WorkerControlQueryFailure `json:"live_failure,omitempty"`
}

type WorkerControlQueryFailure struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Source  string `json:"source,omitempty"`
	Cause   string `json:"cause,omitempty"`
}

type WorkerControlInspector interface {
	InspectWorkerControl(context.Context, LiveControlActor, OpaqueID) (WorkerControlInspection, error)
}

// WorkerControlInspectionStore authorizes the actor before returning an exact
// retained identity/state relationship. It does not resolve mutation aliases.
type WorkerControlInspectionStore interface {
	InspectWorkerOperation(context.Context, LiveControlActor, OpaqueID) (WorkerControlInspection, error)
}
