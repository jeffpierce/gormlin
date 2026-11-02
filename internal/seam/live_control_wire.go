package seam

// Schema names for the worker control surface.
const (
	SchemaLiveControlQuery   = "gormlin.worker.control.query.v1"
	SchemaLiveControlCommand = "gormlin.worker.control.command.v1"
	SchemaLiveControlRead    = "gormlin.worker.control.read.v1"
	SchemaLiveControlHistory = "gormlin.worker.control.history.v1"
)

// LiveControlRequest is the page's worker control query, command, read or
// history request. Which fields are allowed depends on the schema and action;
// the route refuses any other field and checks the exact target the page sends
// back, so the page never builds a target of its own.
type LiveControlRequest struct {
	OperationID    OpaqueID           `json:"operation_id,omitempty"`
	UsageAttemptID OpaqueID           `json:"usage_attempt_id,omitempty"`
	CommandID      OpaqueID           `json:"command_id,omitempty"`
	Target         *LiveControlTarget `json:"target,omitempty"`
	Waiter         *JobWaiterTarget   `json:"waiter,omitempty"`
	Action         LiveControlAction  `json:"action,omitempty"`
	Text           string             `json:"text,omitempty"`
	Limit          *int               `json:"limit,omitempty"`
}

// LiveControlReply answers one worker control request. An Error does not
// establish that the request had no effect; Command, CommandID and Receipts
// carry whatever was retained.
type LiveControlReply struct {
	CommandID OpaqueID               `json:"command_id,omitempty"`
	Target    *LiveControlTarget     `json:"target,omitempty"`
	Command   *LiveControlCommand    `json:"command,omitempty"`
	Receipts  *[]LiveControlReceipt  `json:"receipts,omitempty"`
	Error     *LiveControlReplyError `json:"error,omitempty"`
}

type LiveControlReplyError struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
}
