package child

import (
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeIDs struct {
	AccountID     seam.OpaqueID `json:"account_id,omitempty"`
	RouteInstance seam.OpaqueID `json:"route_instance_id,omitempty"`
	RouteType     seam.OpaqueID `json:"route_type_id,omitempty"`
	VendorModelID string        `json:"vendor_model_id,omitempty"`
}

func routeView(route *seam.RouteModelCoordinate) *routeIDs {
	if route == nil {
		return nil
	}
	return &routeIDs{route.AccountID, route.RouteInstanceID, route.RouteTypeID, route.VendorModelID}
}

// Spawn replies expose lifecycle coordinates without echoing the accepted
// input, model capabilities, credential references, or immutable request dump.
func admissionReply(admission seam.ChildAdmission) any {
	return struct {
		WorkOriginID        seam.OpaqueID `json:"work_origin_id"`
		ChildConversationID seam.OpaqueID `json:"child_conversation_id"`
		ChildAgentID        seam.OpaqueID `json:"child_agent_id"`
		ControlOperationID  seam.OpaqueID `json:"control_operation_id"`
		CommandID           seam.OpaqueID `json:"command_id"`
		ReceiptID           seam.OpaqueID `json:"receipt_id"`
		Model               *routeIDs     `json:"model,omitempty"`
		State               string        `json:"state"`
		LifecycleNote       string        `json:"lifecycle_note"`
		CreatedAt           time.Time     `json:"created_at"`
	}{admission.WorkOriginID, admission.Child.ConversationID, admission.Child.StandingAgentID, admission.OperationID,
		admission.CommandID, admission.ReceiptID, routeView(admission.RouteModel), "admitted",
		"Admission is not provider acceptance; query status by work_origin_id for accepted_operation_id and the terminal report.", admission.CreatedAt}
}

type compactCause struct {
	Source  string `json:"source,omitempty"`
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
}

type compactFailure struct {
	Code      string        `json:"code,omitempty"`
	Message   string        `json:"message,omitempty"`
	CauseType string        `json:"cause_type,omitempty"`
	Cause     *compactCause `json:"cause,omitempty"`
}

type reportLocation struct {
	WorkOriginID        seam.OpaqueID `json:"work_origin_id"`
	ChildConversationID seam.OpaqueID `json:"child_conversation_id"`
}

func failure(err *seam.TypedError) *compactFailure {
	if err == nil {
		return nil
	}
	msg := err.Message
	if len(msg) > 2048 {
		limit := 2048
		for limit > 0 && !utf8.ValidString(msg[:limit]) {
			limit--
		}
		msg = msg[:limit]
	}
	causeMessage := err.UnderlyingCause.Message
	if len(causeMessage) > 1024 {
		limit := 1024
		for limit > 0 && !utf8.ValidString(causeMessage[:limit]) {
			limit--
		}
		causeMessage = causeMessage[:limit]
	}
	return &compactFailure{Code: string(err.Code), Message: msg, CauseType: string(err.CauseType),
		Cause: &compactCause{Source: err.UnderlyingCause.Source, Type: err.UnderlyingCause.Type, Message: causeMessage}}
}

func stopReply(reply seam.ChildStopReply) any {
	view := struct {
		Disposition         string        `json:"disposition"`
		WorkOriginID        seam.OpaqueID `json:"work_origin_id,omitempty"`
		StopID              seam.OpaqueID `json:"stop_id,omitempty"`
		ControlOperationID  seam.OpaqueID `json:"control_operation_id,omitempty"`
		AcceptedOperationID seam.OpaqueID `json:"accepted_operation_id,omitempty"`
		ChildConversationID seam.OpaqueID `json:"child_conversation_id,omitempty"`
		Outcome             seam.Outcome  `json:"outcome,omitempty"`
	}{Disposition: reply.Disposition}
	if reply.Stop != nil {
		view.WorkOriginID, view.StopID, view.ControlOperationID = reply.Stop.Command.ChildWorkOriginID, reply.Stop.StopID, reply.Stop.OperationID
		view.ChildConversationID, view.Outcome = reply.Stop.Child.ConversationID, reply.Stop.Outcome
	}
	if reply.Invocation != nil {
		view.WorkOriginID, view.ChildConversationID = reply.Invocation.WorkOriginID, reply.Invocation.Accepted.ConversationID
		view.ControlOperationID, view.AcceptedOperationID = reply.Invocation.Accepted.OperationID, reply.Invocation.Accepted.OperationID
	}
	return view
}
