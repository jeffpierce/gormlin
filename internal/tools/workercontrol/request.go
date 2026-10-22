package workercontrol

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type request struct {
	Mode           string                  `json:"mode"`
	Action         string                  `json:"action"`
	OperationID    seam.OpaqueID           `json:"operation_id"`
	UsageAttemptID seam.OpaqueID           `json:"usage_attempt_id"`
	Target         *seam.LiveControlTarget `json:"target"`
	Waiter         *seam.JobWaiterTarget   `json:"waiter"`
	Text           string                  `json:"text"`
	CommandID      seam.OpaqueID           `json:"command_id"`
	Limit          *int                    `json:"limit"`
}

func decode(raw []byte) (request, error) {
	var p request
	if len(raw) > 1<<20 || !utf8.Valid(raw) {
		return p, errors.New("worker_control arguments exceed 1 MiB or contain invalid UTF-8")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return p, errors.New("worker_control arguments must be an object")
	}
	for _, key := range []string{"target", "waiter"} {
		if value, present := fields[key]; present {
			var object map[string]json.RawMessage
			if json.Unmarshal(value, &object) != nil || object == nil {
				return p, errors.New("worker_control " + key + " must be the raw object returned by query; quoted JSON strings are not accepted")
			}
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(&struct{}{}) != io.EOF {
		return p, errors.New("invalid worker_control arguments")
	}
	allowed := map[string]bool{"action": true}
	switch p.Action {
	case "query":
		allowed["operation_id"] = true
		if strings.TrimSpace(string(p.OperationID)) == "" {
			return p, errors.New("query requires operation_id")
		}
	case "read":
		allowed["command_id"] = true
		if strings.TrimSpace(string(p.CommandID)) == "" {
			return p, errors.New("read requires command_id")
		}
	case "history":
		allowed["operation_id"], allowed["usage_attempt_id"], allowed["limit"] = true, true, true
		if strings.TrimSpace(string(p.OperationID)) == "" {
			return p, errors.New("history requires operation_id")
		}
		if _, present := fields["limit"]; present && (p.Limit == nil || *p.Limit < 1 || *p.Limit > seam.LiveControlMaxHistory) {
			return p, errors.New("history limit must be between 1 and 128")
		}
	case "stop", "steer", "detach":
		allowed["target"] = true
		if p.Target == nil || p.Target.OperationID == "" || (p.Action != "steer" && (p.Target.UsageAttemptID == "" || p.Target.ControlGeneration == 0)) {
			return p, errors.New("this action requires the exact target returned by query")
		}
		if p.Action == "steer" {
			allowed["mode"] = true
			if p.Mode != "" && p.Mode != "graceful" && p.Mode != "forceful" {
				return p, errors.New("steer mode must be graceful or forceful")
			}
			allowed["text"] = true
			if strings.TrimSpace(p.Text) == "" || !utf8.ValidString(p.Text) {
				return p, errors.New("steer text must be nonblank UTF-8")
			}
		}
		if p.Action == "detach" && p.Waiter == nil {
			allowed["waiter"] = true
			return p, errors.New("detach requires one exact foreground waiter")
		}
		if p.Action == "detach" {
			allowed["waiter"] = true
		}
	default:
		return p, errors.New("unknown worker_control action")
	}
	for _, key := range []string{"operation_id", "usage_attempt_id", "target", "waiter", "text", "command_id", "limit", "mode"} {
		if _, present := fields[key]; present && !allowed[key] {
			return p, disallowedFieldError(key)
		}
	}
	for key := range fields {
		if !allowed[key] {
			return p, errors.New("worker_control field is not allowed for this action")
		}
	}
	return p, nil
}

func disallowedFieldError(key string) error {
	switch key {
	case "operation_id":
		return errors.New("worker_control operation_id is only allowed for query/history; remove it from stop/steer/detach and use target copied from query")
	case "usage_attempt_id":
		return errors.New("worker_control usage_attempt_id is only allowed for history")
	case "target":
		return errors.New("worker_control target is only allowed for stop/steer/detach; query returns it")
	case "waiter":
		return errors.New("worker_control waiter is only allowed for detach; copy one from query.foreground_waiters")
	case "text":
		return errors.New("worker_control text is only allowed for steer")
	case "command_id":
		return errors.New("worker_control command_id is only allowed for read")
	case "limit":
		return errors.New("worker_control limit is only allowed for history")
	default:
		return errors.New("worker_control field is not allowed for this action")
	}
}

func actorFrom(ctx context.Context, call tools.ToolCall) (seam.LiveControlActor, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.OperationID == "" || execution.ToolCallID == "" || execution.ToolCallID != call.ID || execution.StandingAgentID == "" || execution.ConfigRevision.IsZero() || execution.AcceptedOrigin == nil {
		return seam.LiveControlActor{}, errors.New("accepted worker_control caller provenance is missing")
	}
	origin := *execution.AcceptedOrigin
	var principal seam.OpaqueID
	switch origin.Kind {
	case "local-gui":
		if origin.Work != nil {
			return seam.LiveControlActor{}, errors.New("worker_control origin is inconsistent")
		}
		principal = origin.Endpoint.PrincipalID
	case "work":
		if origin.Work == nil {
			return seam.LiveControlActor{}, errors.New("accepted worker_control work origin is missing")
		}
		work := *origin.Work
		origin.Work = &work
		principal = work.Producer.PrincipalID
	default:
		return seam.LiveControlActor{}, errors.New("worker_control requires accepted local-gui or work origin")
	}
	if principal == "" {
		return seam.LiveControlActor{}, errors.New("accepted worker_control principal is missing")
	}
	// Endpoint stays nil: this is an AI actor, requiring durable accepted-operation
	// qualification by the service, not the GUI endpoint authorization branch.
	return seam.LiveControlActor{PrincipalID: principal, OperationID: execution.OperationID,
		ToolCallID: execution.ToolCallID, StandingAgentID: execution.StandingAgentID,
		ConfigRevision: execution.ConfigRevision, Origin: origin}, nil
}

func commandID(actor seam.LiveControlActor) seam.OpaqueID {
	// Exclude action/target/text: changed reuse of the same accepted tool call must
	// conflict in the durable journal instead of minting another provider effect.
	raw, _ := json.Marshal([]string{"gormlin.worker_control.command.v1", string(actor.OperationID), actor.ToolCallID})
	digest := sha256.Sum256(raw)
	return seam.OpaqueID(hex.EncodeToString(digest[:]))
}
