package contextcompact

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/palacescope"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	maxDocumentBytes  = 64 << 10
	maxArgumentsBytes = 2*maxDocumentBytes + 8192
)

type Config struct {
	Store             seam.MessageStore
	Bootstrap         seam.PalaceBootstrapService
	RequestControlled func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error)
	RequestSummarize  func(context.Context, seam.OpaqueID) error
}

type params struct {
	Action         string                     `json:"action"`
	SessionSummary string                     `json:"session_summary,omitempty"`
	Handoff        string                     `json:"handoff,omitempty"`
	Profile        string                     `json:"profile,omitempty"`
	Scope          *seam.PalaceBootstrapScope `json:"scope,omitempty"`
}

type predecessor struct {
	ConversationID seam.OpaqueID `json:"conversation_id"`
	HeadID         seam.OpaqueID `json:"head_id"`
	Generation     int           `json:"generation"`
}
type response struct {
	Action      string        `json:"action"`
	Phase       string        `json:"phase"`
	RequestID   seam.OpaqueID `json:"request_id"`
	Predecessor *predecessor  `json:"predecessor,omitempty"`
	Error       *compactError `json:"error,omitempty"`
}
type compactError struct {
	Code    seam.Code     `json:"code,omitempty"`
	Message string        `json:"message"`
	Cause   *compactCause `json:"cause,omitempty"`
}
type compactCause struct {
	Source  string `json:"source,omitempty"`
	Type    string `json:"type,omitempty"`
	Message string `json:"message,omitempty"`
}

func Handler(cfg Config) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if ctx == nil || ctx.Err() != nil || cfg.Store == nil || cfg.RequestControlled == nil || cfg.RequestSummarize == nil {
			return failure("context_compact authority is unavailable; retry after the host restores it", nil)
		}
		if call.Name != ToolName || call.ID == "" {
			return invalid("tool call identity is invalid")
		}
		p, err := decode(call.Arguments)
		if err != nil {
			return invalid("invalid context_compact arguments")
		}
		execution, origin, writer, err := acceptedCaller(ctx, call.ID)
		if err != nil {
			return invalid("accepted context_compact caller provenance is unavailable")
		}
		requestID := commandID(execution.OperationID, call.ID)
		switch p.Action {
		case "summarize":
			if p.SessionSummary != "" || p.Handoff != "" || p.Profile != "" || p.Scope != nil {
				return invalid("summarize accepts only action")
			}
			if err := cfg.RequestSummarize(ctx, execution.OperationID); err != nil {
				return failure("summary request failed; retry only after checking whether compaction was requested", err)
			}
			return encode(response{Action: p.Action, Phase: "requested", RequestID: requestID})
		case "controlled":
			if err := validateControlled(p); err != nil {
				return invalid(err.Error())
			}
			route, err := palacescope.ResolveWorkspaceBootstrap(ctx, execution.WorkspaceRoot, cfg.Bootstrap,
				seam.PalaceBootstrapRequest{Profile: p.Profile, Scope: cloneScope(p.Scope)}, execution.ExplicitPersonalPalaceDatabase)
			if err != nil {
				return failure("workspace Palace routing could not be resolved; no rollover was submitted", err)
			}
			if !palacescope.BootstrapRequestHasRoute(route.Request) {
				return invalid("controlled requires a known profile, configured workspace route, or explicit Palace scope")
			}
			if route.Request.Profile == "" && (route.ResolvedScope.Sessions == "" || route.ResolvedScope.Handoff == "") {
				return invalid("controlled explicit scope must include both sessions and handoff roles; name a configured profile or provide both roles")
			}
			p.Profile = route.Request.Profile
			if route.ScopeResolved {
				p.Scope = &route.ResolvedScope
			} else {
				p.Scope = cloneScope(route.Request.Scope)
			}
			transcript, err := cfg.Store.LoadTranscript(ctx, origin.ConversationID)
			if err != nil {
				return failure("could not read the current conversation head; retry after the store is available", err)
			}
			if transcript.Conversation.ConversationID != origin.ConversationID || transcript.Conversation.HeadID == "" || transcript.Conversation.Generation < 0 {
				return failure("the store returned a mismatched or incomplete conversation head; refresh the conversation and retry", nil)
			}
			// A work invocation has no GUI attachment. Its host-stamped accepted
			// origin and exact operation are the ownership coordinates; the store
			// validates those against the immutable work origin and active source.
			if origin.Kind == seam.WriterKindLocalGUI && (origin.AttachmentID == "" || origin.AttachmentRevision <= 0) {
				return invalid("controlled rollover requires the accepted conversation attachment")
			}
			if origin.Kind == seam.WriterKindWork && origin.Work == nil {
				return invalid("controlled rollover requires the accepted work invocation")
			}
			sourceDigest, err := digest(digestSource{SessionSummary: p.SessionSummary, Handoff: p.Handoff, Profile: p.Profile, Scope: p.Scope})
			if err != nil {
				return failure("could not fingerprint the rollover request; no request was submitted", err)
			}
			rollover, err := cfg.RequestControlled(ctx, seam.ContextRolloverStart{
				CommandID: requestID, Attachment: origin.AttachmentCoordinate, ExpectedHeadID: transcript.Conversation.HeadID,
				ExpectedGeneration: transcript.Conversation.Generation, Trigger: "keyframe-prompted", SourceDigest: sourceDigest,
				SourceOperationID: execution.OperationID, PreparedSession: p.SessionSummary, PreparedHandoff: p.Handoff,
				Profile: p.Profile, Scope: cloneScope(p.Scope), Writer: writer,
			})
			pred := predecessor{ConversationID: origin.ConversationID, HeadID: transcript.Conversation.HeadID, Generation: transcript.Conversation.Generation}
			if err != nil {
				return failureWithPredecessor("unknown", requestID, &pred, "rollover request did not return a confirmed result; inspect the conversation before retrying", err)
			}
			if rollover.CommandID != "" && rollover.CommandID != requestID {
				return failureWithPredecessor("unknown", requestID, &pred, "host returned a mismatched rollover request ID; inspect the conversation before retrying", nil)
			}
			if rollover.Predecessor.ConversationID != "" && (rollover.Predecessor.ConversationID != pred.ConversationID || rollover.Predecessor.HeadID != pred.HeadID || rollover.Predecessor.Generation != pred.Generation) {
				return failureWithPredecessor("unknown", requestID, &pred, "conversation head changed during rollover request; refresh before retrying", nil)
			}
			// The callback records intent and ends this operation. The successor
			// lifecycle has not completed when this tool result reaches the model.
			return encode(response{Action: p.Action, Phase: "requested", RequestID: requestID, Predecessor: &pred})
		default:
			return invalid("unknown context_compact action")
		}
	}
}

func decode(raw []byte) (params, error) {
	if len(raw) == 0 || len(raw) > maxArgumentsBytes || !utf8.Valid(raw) {
		return params{}, errors.New("arguments outside bound")
	}
	var p params
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return params{}, err
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return params{}, errors.New("trailing arguments")
	}
	return p, nil
}

func validateControlled(p params) error {
	if strings.TrimSpace(p.SessionSummary) == "" || strings.TrimSpace(p.Handoff) == "" {
		return errors.New("controlled requires non-empty session_summary and handoff text")
	}
	if len(p.SessionSummary) > maxDocumentBytes || len(p.Handoff) > maxDocumentBytes {
		return errors.New("session_summary and handoff must each be at most 65536 UTF-8 bytes")
	}
	if !utf8.ValidString(p.SessionSummary) || !utf8.ValidString(p.Handoff) {
		return errors.New("session_summary and handoff must be valid UTF-8 text")
	}
	if len(p.Profile) > 512 || strings.TrimSpace(p.Profile) != p.Profile {
		return errors.New("profile must be a trimmed profile name no longer than 512 bytes")
	}
	if p.Scope != nil {
		for name, value := range map[string]string{"personal": p.Scope.Personal, "shared": p.Scope.Shared, "about": p.Scope.About, "project": p.Scope.Project, "sessions": p.Scope.Sessions, "handoff": p.Scope.Handoff} {
			if value != "" && (len(value) > 512 || strings.TrimSpace(value) != value) {
				return errors.New("scope role " + name + " must be a trimmed catalog database name no longer than 512 bytes")
			}
		}
	}
	return nil
}
func cloneScope(s *seam.PalaceBootstrapScope) *seam.PalaceBootstrapScope {
	if s == nil {
		return nil
	}
	c := *s
	return &c
}

func acceptedCaller(ctx context.Context, callID string) (tools.ExecutionContext, seam.AcceptedOrigin, seam.WriterStamp, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.OperationID == "" || execution.StandingAgentID == "" || execution.ConfigRevision.IsZero() ||
		execution.ToolCallID == "" || execution.ToolCallID != callID || execution.AcceptedOrigin == nil {
		return tools.ExecutionContext{}, seam.AcceptedOrigin{}, seam.WriterStamp{}, errors.New("execution provenance missing")
	}
	origin := *execution.AcceptedOrigin
	if origin.ConversationID == "" || origin.Endpoint.EndpointID == "" || origin.Endpoint.HostID == "" ||
		origin.Endpoint.PrincipalID == "" || origin.Endpoint.Generation <= 0 {
		return tools.ExecutionContext{}, seam.AcceptedOrigin{}, seam.WriterStamp{}, errors.New("accepted origin incomplete")
	}
	var principal seam.OpaqueID
	switch origin.Kind {
	case seam.WriterKindLocalGUI:
		if origin.Work != nil || origin.AttachmentID == "" || origin.AttachmentRevision <= 0 {
			return tools.ExecutionContext{}, seam.AcceptedOrigin{}, seam.WriterStamp{}, errors.New("local attachment missing")
		}
		principal = origin.Endpoint.PrincipalID
	case seam.WriterKindWork:
		if origin.Work == nil || origin.Work.WorkOriginID == "" || origin.Work.Producer.PrincipalID == "" {
			return tools.ExecutionContext{}, seam.AcceptedOrigin{}, seam.WriterStamp{}, errors.New("work origin missing")
		}
		principal = origin.Work.Producer.PrincipalID
	default:
		return tools.ExecutionContext{}, seam.AcceptedOrigin{}, seam.WriterStamp{}, errors.New("unsupported accepted origin")
	}
	if principal != origin.Endpoint.PrincipalID {
		return tools.ExecutionContext{}, seam.AcceptedOrigin{}, seam.WriterStamp{}, errors.New("origin principal mismatch")
	}
	writer, ok := seam.WriterFrom(ctx)
	if !ok || writer.OperationID != string(execution.OperationID) || writer.Principal != string(execution.StandingAgentID) || writer.Kind != origin.Kind {
		return tools.ExecutionContext{}, seam.AcceptedOrigin{}, seam.WriterStamp{}, errors.New("host writer stamp mismatch")
	}
	if origin.Work != nil {
		work := *origin.Work
		origin.Work = &work
	}
	return execution, origin, writer, nil
}

func encode(value response) (tools.ToolResult, error) { return tools.JSONResult(value) }
func invalid(message string) (tools.ToolResult, error) {
	out, err := tools.JSONResult(struct {
		Error string `json:"error"`
	}{message})
	out.IsError = true
	return out, err
}
func failure(message string, cause error) (tools.ToolResult, error) {
	return failureWithPredecessor("unavailable", "", nil, message, cause)
}
func failureWithPredecessor(phase string, requestID seam.OpaqueID, pred *predecessor, message string, cause error) (tools.ToolResult, error) {
	ce := compactError{Message: message}
	var typed seam.TypedError
	var typedPtr *seam.TypedError
	if errors.As(cause, &typed) {
		ce.Code, ce.Cause = typed.Code, boundedCause(typed.UnderlyingCause)
		if message := boundedText(typed.Message); message != "" {
			ce.Message = message
		}
	} else if errors.As(cause, &typedPtr) && typedPtr != nil {
		ce.Code, ce.Cause = typedPtr.Code, boundedCause(typedPtr.UnderlyingCause)
		if message := boundedText(typedPtr.Message); message != "" {
			ce.Message = message
		}
	} else if cause != nil {
		ce.Cause = &compactCause{Type: boundedText(reflect.TypeOf(cause).String())}
	}
	out, err := tools.JSONResult(response{Action: ToolName, Phase: phase, RequestID: requestID, Predecessor: pred, Error: &ce})
	out.IsError = true
	return out, err
}
func boundedCause(value seam.UnderlyingCause) *compactCause {
	return &compactCause{Source: boundedText(value.Source), Type: boundedText(value.Type), Message: boundedText(value.Message)}
}
func boundedText(value string) string {
	value = strings.TrimSpace(value)
	var out strings.Builder
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if out.Len()+len(string(r)) > 256 {
			break
		}
		out.WriteRune(r)
	}
	return out.String()
}
