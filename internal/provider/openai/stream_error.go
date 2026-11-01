package openai

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type streamFailure struct {
	Source, Code, Type, Param, Message string
}

func parseStreamFailure(source, event string, raw []byte) streamFailure {
	f := streamFailure{Source: source, Type: "unparsed_error_event"}
	var wire struct {
		Code    string `json:"code"`
		Type    string `json:"type"`
		Param   string `json:"param"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Param   string `json:"param"`
			Message string `json:"message"`
		} `json:"error"`
		Response *struct {
			Error *struct {
				Code    string `json:"code"`
				Type    string `json:"type"`
				Param   string `json:"param"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &wire) == nil {
		code, typ, param, message := wire.Code, wire.Type, wire.Param, wire.Message
		if wire.Error != nil {
			code, typ, param, message = wire.Error.Code, wire.Error.Type, wire.Error.Param, wire.Error.Message
		}
		if wire.Response != nil && wire.Response.Error != nil {
			code, typ, param, message = wire.Response.Error.Code, wire.Response.Error.Type, wire.Response.Error.Param, wire.Response.Error.Message
		}
		f.Code, f.Type, f.Param, f.Message = boundedCode(code), boundedCode(typ), boundedField(param, 64), boundedMessage(message)
		if f.Code != "" || f.Type != "" || f.Message != "" {
			if f.Type == "" {
				f.Type = event
			}
		}
	}
	return f
}

func boundedField(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit || strings.ContainsAny(value, "\r\n") {
		return ""
	}
	return value
}

func boundedCode(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if len(value) == 0 || len(value) > 64 {
		return ""
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '.' && r != '-' {
			return ""
		}
	}
	return value
}

func boundedMessage(value string) string {
	var b strings.Builder
	count := 0
	for _, r := range value {
		if unicode.IsControl(r) && r != ' ' {
			continue
		}
		if count >= 512 {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func (f streamFailure) typed() seam.TypedError {
	code := seam.CodeProviderRejected
	if f.Code == "rate_limit_exceeded" {
		code = seam.CodeRateLimited
	}
	message := "OpenAI ended the reply with an error."
	if f.Code != "" {
		message = "OpenAI ended the reply with an error (" + f.Code + ")."
	}
	typ := f.Code
	if typ == "" {
		typ = f.Type
	}
	return seam.TypedError{Code: code, Phase: seam.PhaseProvider,
		Retryability: seam.RetryCauseDependent, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationTransient,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: f.Source, Type: typ, Message: f.Message}}
}

func failStream(req seam.DispatchRequest, sink seam.StreamSink, seq int64, failure streamFailure, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	typed := failure.typedFor(req)
	cause := typed.UnderlyingCause
	if len(out.Evidence) > 0 {
		cause.ProviderRequestID = out.Evidence[0].ProviderRequestID
		if failure.Code != "" {
			out.Evidence[0].ProviderErrorCode = failure.Code
		}
	}
	out.Failure = &typed
	out.TerminalEventType = seam.StreamMessageFailed
	if err := sink.Emit(failureEvent(req, seq, cause)); err != nil {
		return out, err
	}
	return out, typed
}

func failureEvent(req seam.DispatchRequest, seq int64, cause seam.UnderlyingCause) seam.StreamEvent {
	event := event(req, seq, seam.StreamMessageFailed, nil, true)
	event.UnderlyingCause = &cause
	return event
}
