package standingagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	maxArguments = 1 << 20
	maxResult    = 16 << 20
	Source       = "agent_tool"
)

const CodeUnavailable = seam.CodeAgentUnavailable

type Config struct {
	Lifetime context.Context
	Store    *conversation.Store
	Control  seam.ConfigControl
	Capture  CaptureSource
}

type request struct {
	Action           *string          `json:"action"`
	StandingAgentID  *string          `json:"standing_agent_id"`
	ExpectedRevision *uint64          `json:"expected_revision"`
	Definition       *definitionInput `json:"definition"`
	fields           map[string]json.RawMessage
}

type definitionInput struct {
	StandingAgentID            *string         `json:"standing_agent_id"`
	ExpectedDefinitionRevision *uint64         `json:"expected_definition_revision"`
	DisplayName                *string         `json:"display_name"`
	Enabled                    *bool           `json:"enabled"`
	Instructions               *string         `json:"instructions"`
	DefaultModelBindingID      *string         `json:"default_model_binding_id"`
	PalaceSources              json.RawMessage `json:"palace_sources"`
	Election                   json.RawMessage `json:"election"`
	fields                     map[string]json.RawMessage
}

type definitionSummary struct {
	StandingAgentID       seam.OpaqueID                    `json:"standing_agent_id"`
	Revision              uint64                           `json:"revision"`
	Digest                string                           `json:"digest"`
	DisplayName           string                           `json:"display_name"`
	Enabled               bool                             `json:"enabled"`
	Standing              bool                             `json:"standing"`
	DefaultModelBindingID seam.OpaqueID                    `json:"default_model_binding_id"`
	Source                *seam.StandingAgentElectedSource `json:"source,omitempty"`
	Persona               *seam.PalaceInstructionRef       `json:"persona,omitempty"`
	Role                  *seam.PalaceInstructionRef       `json:"role,omitempty"`
}

type listReply struct {
	Revision            uint64              `json:"revision"`
	YourStandingAgentID seam.OpaqueID       `json:"your_standing_agent_id"`
	StandingAgents      []definitionSummary `json:"standing_agents"`
}

type getReply struct {
	Revision      uint64                       `json:"revision"`
	StandingAgent seam.StandingAgentDefinition `json:"standing_agent"`
}

type errorReply struct {
	Code    seam.Code                `json:"code"`
	Message string                   `json:"message"`
	Receipt *seam.ConfigApplyReceipt `json:"receipt"`
}

func Handler(cfg Config) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Store == nil || cfg.Control == nil {
			return errorResult(CodeUnavailable, "standing-agent authority is unavailable", nil), nil
		}
		p, err := decode(call.Arguments)
		if err != nil {
			return errorResult(seam.CodeConfigInvalid, err.Error(), nil), nil
		}
		if shapeErr := validateActionShape(p); shapeErr != nil {
			return errorResult(seam.CodeConfigInvalid, shapeErr.Error(), nil), nil
		}
		execution, _, endpoint, err := qualify(ctx, cfg, call)
		if err != nil {
			return errorResult(seam.CodeConfigInvalid, err.Error(), nil), nil
		}
		switch *p.Action {
		case "list":
			view, readErr := cfg.Control.ReadConfig(ctx)
			if readErr != nil {
				return errorResult(CodeUnavailable, "standing-agent configuration is unavailable", nil), nil
			}
			return boundedJSON(listReply{Revision: view.Revision, YourStandingAgentID: seam.OpaqueID(execution.StandingAgentID), StandingAgents: summaries(view.StandingAgents)})
		case "get":
			view, readErr := cfg.Control.ReadConfig(ctx)
			if readErr != nil {
				return errorResult(CodeUnavailable, "standing-agent configuration is unavailable", nil), nil
			}
			var found *seam.StandingAgentDefinition
			for i := range view.StandingAgents {
				if string(view.StandingAgents[i].StandingAgentID) == *p.StandingAgentID {
					copy := view.StandingAgents[i]
					found = &copy
					break
				}
			}
			if found == nil {
				return errorResult(CodeUnavailable, "standing-agent definition is unavailable", nil), nil
			}
			return boundedJSON(getReply{Revision: view.Revision, StandingAgent: *found})
		case "save":
			captured, captureErr := captureShortSources(ctx, cfg.Capture, p.Definition.PalaceSources)
			if captureErr != nil {
				return errorResult(seam.CodeConfigInvalid, captureErr.Error(), nil), nil
			}
			p.Definition.PalaceSources = captured
			edit, editErr := p.Definition.edit()
			if editErr != nil {
				return errorResult(seam.CodeConfigInvalid, editErr.Error(), nil), nil
			}
			commandIDRaw, _ := json.Marshal([]string{"gormlin.standing_agent.save.v1", string(execution.OperationID), call.ID})
			digest := sha256.Sum256(commandIDRaw)
			command := seam.ConfigApplyCommand{
				CommandID:        seam.OpaqueID(hex.EncodeToString(digest[:])),
				ExpectedRevision: *p.ExpectedRevision,
				Patch:            seam.ConfigPatch{StandingAgent: &edit},
				Source:           Source,
				Endpoint:         &endpoint,
			}
			receipt, applyErr := cfg.Control.ApplyConfig(ctx, command)
			if applyErr != nil {
				return errorResult(authorityCode(applyErr), authorityMessage(applyErr), receiptPtr(receipt)), nil
			}
			if receipt.Outcome != "applied" {
				code := receipt.ErrorCode
				if code == "" {
					code = seam.CodeConfigInvalid
				}
				return errorResult(code, receipt.Message, &receipt), nil
			}
			return boundedJSON(receipt)
		default:
			return errorResult(seam.CodeConfigInvalid, "unknown standing-agent action", nil), nil
		}
	}
}

func decode(raw []byte) (request, error) {
	if len(raw) > maxArguments {
		return request{}, errors.New("standing-agent arguments exceed 1 MiB")
	}
	var p request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return request{}, errors.New("invalid standing-agent arguments")
	}
	if err := ensureEOF(dec); err != nil {
		return request{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return request{}, errors.New("standing-agent arguments must be an object")
	}
	p.fields = fields
	if p.Definition != nil {
		_ = json.Unmarshal(fields["definition"], &p.Definition.fields)
	}
	if p.Action == nil || *p.Action == "" {
		return request{}, errors.New("standing-agent action is required")
	}
	return p, nil
}

func (p request) has(name string) bool {
	_, ok := p.fields[name]
	return ok
}

func ensureEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing standing-agent arguments")
	}
	return nil
}

func qualify(ctx context.Context, cfg Config, call tools.ToolCall) (tools.ExecutionContext, seam.Accepted, seam.SurfaceEndpoint, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if call.ID == "" || execution.OperationID == "" || execution.StandingAgentID == "" || execution.AcceptedOrigin == nil || execution.AcceptedOrigin.Kind == "" || execution.ConfigRevision.IsZero() {
		return execution, seam.Accepted{}, seam.SurfaceEndpoint{}, errors.New("accepted standing-agent caller provenance is missing")
	}
	if execution.ToolCallID != "" && execution.ToolCallID != call.ID {
		return execution, seam.Accepted{}, seam.SurfaceEndpoint{}, errors.New("host tool call coordinate does not match dispatch")
	}
	ep := execution.AcceptedOrigin.Endpoint
	if ep.EndpointID == "" || ep.Generation < 1 || ep.PrincipalID == "" {
		return execution, seam.Accepted{}, seam.SurfaceEndpoint{}, errors.New("accepted standing-agent endpoint is incomplete")
	}
	_, caller, accepted, err := cfg.Store.OpenMessageWorkProducer(ctx, cfg.Lifetime, execution.OperationID)
	if err != nil {
		return execution, seam.Accepted{}, seam.SurfaceEndpoint{}, errors.New("accepted standing-agent caller is unavailable")
	}
	if caller.PrincipalID != ep.PrincipalID || caller.ConversationID != execution.AcceptedOrigin.ConversationID || caller.StandingAgentID != execution.StandingAgentID || accepted.ConversationID != execution.AcceptedOrigin.ConversationID || accepted.StandingAgentID != execution.StandingAgentID || accepted.ConfigRevision.IsZero() || accepted.ConfigRevision.String() != execution.ConfigRevision.String() {
		return execution, seam.Accepted{}, seam.SurfaceEndpoint{}, errors.New("accepted standing-agent caller provenance mismatch")
	}
	return execution, accepted, ep, nil
}

func summaries(defs []seam.StandingAgentDefinition) []definitionSummary {
	out := make([]definitionSummary, 0, len(defs))
	for _, d := range defs {
		out = append(out, definitionSummary{StandingAgentID: d.StandingAgentID, Revision: d.Revision, Digest: d.Digest, DisplayName: d.DisplayName, Enabled: d.Enabled,
			Standing: d.Standing, DefaultModelBindingID: d.DefaultModelBindingID, Source: d.Source,
			Persona: seam.ClonePalaceInstructionRef(d.Persona), Role: seam.ClonePalaceInstructionRef(d.Role)})
	}
	return out
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return errorResult(seam.CodeConfigInvalid, "standing-agent result could not be encoded", nil), nil
	}
	if len(raw) > maxResult {
		return errorResult(seam.CodeConfigInvalid, "standing-agent result exceeds 16 MiB", nil), nil
	}
	return tools.JSONResult(value)
}

func errorResult(code seam.Code, message string, receipt *seam.ConfigApplyReceipt) tools.ToolResult {
	if code == "" {
		code = seam.CodeConfigInvalid
	}
	if message == "" {
		message = "standing-agent request was rejected"
	}
	r, err := tools.JSONResult(errorReply{Code: code, Message: message, Receipt: receipt})
	if err != nil {
		r = tools.TextResult(fmt.Sprintf(`{"code":%q,"message":%q}`, code, message))
	}
	r.IsError = true
	return r
}

func receiptPtr(r seam.ConfigApplyReceipt) *seam.ConfigApplyReceipt {
	if r.CommandID == "" && r.ReceiptID == "" && r.Outcome == "" {
		return nil
	}
	return &r
}

func authorityCode(err error) seam.Code {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return typed.Code
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return typedPtr.Code
	}
	return CodeUnavailable
}
