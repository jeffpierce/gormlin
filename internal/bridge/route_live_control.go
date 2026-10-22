package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaLiveControlQuery   = "gormlin.worker.control.query.v1"
	SchemaLiveControlCommand = "gormlin.worker.control.command.v1"
	SchemaLiveControlRead    = "gormlin.worker.control.read.v1"
	SchemaLiveControlHistory = "gormlin.worker.control.history.v1"
)

func init() {
	for _, schema := range []string{SchemaLiveControlQuery, SchemaLiveControlRead, SchemaLiveControlHistory} {
		schemaTable[KindQuery][schema] = struct{}{}
	}
	schemaTable[KindCommand][SchemaLiveControlCommand] = struct{}{}
	for _, schema := range []string{SchemaLiveControlQuery, SchemaLiveControlCommand, SchemaLiveControlRead, SchemaLiveControlHistory} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

type liveControlPayload struct {
	OperationID    seam.OpaqueID           `json:"operation_id"`
	UsageAttemptID seam.OpaqueID           `json:"usage_attempt_id"`
	CommandID      seam.OpaqueID           `json:"command_id"`
	Target         *seam.LiveControlTarget `json:"target"`
	Waiter         *seam.JobWaiterTarget   `json:"waiter"`
	Action         seam.LiveControlAction  `json:"action"`
	Text           string                  `json:"text"`
	Limit          *int                    `json:"limit"`
}

type liveControlReply struct {
	CommandID seam.OpaqueID              `json:"command_id,omitempty"`
	Target    *seam.LiveControlTarget    `json:"target,omitempty"`
	Command   *seam.LiveControlCommand   `json:"command,omitempty"`
	Receipts  *[]seam.LiveControlReceipt `json:"receipts,omitempty"`
	Error     *liveControlReplyError     `json:"error,omitempty"`
}

type liveControlReplyError struct {
	Code    seam.Code `json:"code"`
	Message string    `json:"message"`
}

func (r *Router) routeLiveControl(env Envelope, deps Deps, log *slog.Logger) {
	if deps.LiveControls == nil || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Worker controls are unavailable.", log)
		return
	}
	request, err := decodeLiveControl(env)
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
		return
	}
	// Copy the current host endpoint before asynchronous admission. No decoded
	// actor, principal, or endpoint can replace this authority witness.
	endpoint := *deps.Endpoint
	if endpoint.EndpointID == "" || endpoint.PrincipalID == "" || endpoint.Generation < 1 {
		r.replyError(env, seam.CodeRouteUnavailable, "Worker control endpoint is unavailable.", log)
		return
	}
	actor := seam.LiveControlActor{PrincipalID: endpoint.PrincipalID, Endpoint: &endpoint}
	lane, budget := seam.LaneDiagnostic, 5*time.Second
	if env.SchemaVersion == SchemaLiveControlCommand {
		lane, budget = seam.LaneCommand, 50*time.Second
		if request.Action == seam.LiveControlStop {
			lane = seam.LaneCancel
		}
	}
	ok, rejection := deps.Lanes.SubmitRecovery(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		reply, callErr := executeLiveControl(ctx, deps.LiveControls, actor, env.SchemaVersion, request)
		if callErr != nil {
			reply.Error = &liveControlReplyError{Code: typedCode(callErr, seam.CodeRouteUnavailable),
				Message: "The worker control request could not be settled. Preserve any returned command and read its retained state; this error does not establish no effect."}
			log.Warn("worker control request unsettled", "receipt", true, "schema", env.SchemaVersion,
				"correlation_id", env.CorrelationID, "control_command_id", reply.CommandID, "code", reply.Error.Code)
		}
		raw, encodeErr := json.Marshal(reply)
		if encodeErr != nil || len(raw) > 16<<20 {
			// Keep the lookup coordinate even if a history/result exceeds the wire
			// bound. Never translate a failed delivery into a no-effect receipt.
			reply = liveControlReply{CommandID: reply.CommandID, Error: &liveControlReplyError{
				Code: seam.CodeProtocolUnqualified, Message: "The retained control reply exceeds its read limit or could not be encoded. Read the command by command_id or request a smaller history; delivery failure does not establish no effect."}}
			log.Warn("worker control reply bounded", "receipt", true, "schema", env.SchemaVersion,
				"correlation_id", env.CorrelationID, "control_command_id", reply.CommandID)
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func executeLiveControl(ctx context.Context, control seam.LiveWorkerControl, actor seam.LiveControlActor, schema string, p liveControlPayload) (liveControlReply, error) {
	var reply liveControlReply
	var err error
	switch schema {
	case SchemaLiveControlQuery:
		var target seam.LiveControlTarget
		target, err = control.QueryLiveControl(ctx, actor, p.OperationID)
		if err == nil {
			reply.Target = &target
		}
	case SchemaLiveControlCommand, SchemaLiveControlRead:
		reply.CommandID = p.CommandID
		var command seam.LiveControlCommand
		if schema == SchemaLiveControlCommand {
			command, err = control.ControlLive(ctx, seam.LiveControlBegin{
				CommandID: p.CommandID, Actor: actor, Target: *p.Target, Action: p.Action, Text: p.Text, Waiter: p.Waiter})
		} else {
			command, err = control.ReadLiveControl(ctx, actor, p.CommandID)
		}
		// Settlement can fail after issue. Preserve the canonical command next to
		// the fixed error instead of discarding it through generic replyError.
		if command.CommandID != "" {
			reply.Command = &command
		}
	case SchemaLiveControlHistory:
		limit := seam.LiveControlMaxHistory
		if p.Limit != nil {
			limit = *p.Limit
		}
		var receipts []seam.LiveControlReceipt
		receipts, err = control.LiveControlHistory(ctx, actor, seam.LiveControlHistoryQuery{
			OperationID: p.OperationID, UsageAttemptID: p.UsageAttemptID, Limit: limit})
		if err == nil {
			if receipts == nil {
				receipts = []seam.LiveControlReceipt{}
			}
			reply.Receipts = &receipts
		}
	}
	return reply, err
}

func decodeLiveControl(env Envelope) (liveControlPayload, error) {
	var p liveControlPayload
	if len(env.Payload) > 1<<20 || !utf8.Valid(env.Payload) {
		return p, errors.New("Worker control payload exceeds 1 MiB or contains invalid UTF-8.")
	}
	d := json.NewDecoder(bytes.NewReader(env.Payload))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(&struct{}{}) != io.EOF {
		return p, errors.New("Malformed worker control payload.")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(env.Payload, &fields) != nil || fields == nil {
		return p, errors.New("Worker control payload must be an object.")
	}
	allowed := map[string]bool{}
	switch env.SchemaVersion {
	case SchemaLiveControlQuery:
		allowed["operation_id"] = true
		if strings.TrimSpace(string(p.OperationID)) == "" {
			return p, errors.New("Worker control query requires operation_id.")
		}
	case SchemaLiveControlRead:
		allowed["command_id"] = true
		if strings.TrimSpace(string(p.CommandID)) == "" {
			return p, errors.New("Worker control read requires command_id.")
		}
	case SchemaLiveControlHistory:
		allowed["operation_id"], allowed["usage_attempt_id"], allowed["limit"] = true, true, true
		if strings.TrimSpace(string(p.OperationID)) == "" {
			return p, errors.New("Worker control history requires operation_id.")
		}
		if _, present := fields["limit"]; present && (p.Limit == nil || *p.Limit < 1 || *p.Limit > seam.LiveControlMaxHistory) {
			return p, errors.New("Worker control history limit must be between 1 and 128.")
		}
	case SchemaLiveControlCommand:
		allowed["target"] = true
		if p.Target == nil || p.Target.OperationID == "" || p.Target.UsageAttemptID == "" || p.Target.ControlGeneration == 0 {
			return p, errors.New("Worker control requires the exact target returned by query.")
		}
		allowed["command_id"], allowed["action"] = true, true
		if strings.TrimSpace(string(p.CommandID)) == "" {
			return p, errors.New("Worker control mutation requires command_id.")
		}
		switch p.Action {
		case seam.LiveControlSteer:
			allowed["text"] = true
			if strings.TrimSpace(p.Text) == "" || !utf8.ValidString(p.Text) || len(p.Text) > seam.LiveControlMaxTextBytes {
				return p, errors.New("Steer text must be nonblank UTF-8 and at most 64 KiB.")
			}
		case seam.LiveControlDetach:
			allowed["waiter"] = true
			if p.Waiter == nil {
				return p, errors.New("Worker control detach requires one exact foreground waiter.")
			}
		case seam.LiveControlStop:
		default:
			return p, errors.New("Worker control action must be stop, steer, or detach.")
		}
	default:
		return p, errors.New("Unsupported worker control schema.")
	}
	for field := range fields {
		if !allowed[field] {
			return p, errors.New("Worker control field is not allowed for this schema or action.")
		}
	}
	return p, nil
}
