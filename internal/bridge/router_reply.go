package bridge

import (
	"errors"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// replyError posts a typed gormlin.bridge.error.v1 for env's correlation id. The
// cause_type of the 2026-09-21 wire-contract amendment is derived from code
// alone here: a caller that reached this overload has no typed host error left to
// read. Where code alone cannot say which refusal happened, the field is omitted
// and the consumer falls back to code.
func (r *Router) replyError(env Envelope, code seam.Code, msg string, log *slog.Logger) {
	r.replyErrorCause(env, code, msg, refusalForCode(code), log)
}

// replyTypedError is the classified path: it prefers the refusal the host's own
// typed error carries, because that producer owns the mapping from its typed
// refusal vocabulary into the closed wire set. It falls back to the code table
// and then to an omitted field. Route handlers that hold the error should call
// this instead of replyError so a refusal reaches the page as glyph+word.
func (r *Router) replyTypedError(env Envelope, err error, fallback seam.Code, msg string, log *slog.Logger) {
	code := typedCode(err, fallback)
	cause := typedRefusal(err)
	if cause == seam.RefusalUnclassified {
		cause = refusalForCode(code)
	}
	r.replyErrorCause(env, code, msg, cause, log)
}

// replyErrorCause is the single shaping point for a bridge error reply. cause is
// a classification only: seam drops anything unregistered, and the log carries
// the same value so a refusal is diagnosable without reading the page. A
// refusal the host gives a well-formed request in the current state is an Info
// receipt; every other cause, unclassified included, is a fault and a warning.
func (r *Router) replyErrorCause(env Envelope, code seam.Code, msg string, cause seam.RefusalCause, log *slog.Logger) {
	wire := cause.Wire()
	attrs := []any{"module", string(seam.ModuleBridge), "schema", SchemaBridgeError,
		"code", string(code), "cause_type", string(wire), "correlation_id", env.CorrelationID,
		"kind_seen", string(env.Kind), "schema_version_seen", env.SchemaVersion}
	if stateRefusals[wire] {
		log.Info("bridge: reply refusal", append(attrs, "receipt", true)...)
	} else {
		log.Warn("bridge: reply error", attrs...)
	}
	kind, payload := ErrorReplyCause(env.CorrelationID, code, msg, wire, env)
	r.post(kind, payload, env.CorrelationID)
}

// typedRefusal reads the refusal a host typed error already classified, whether
// it arrives as a value, a pointer, or wrapped.
func typedRefusal(err error) seam.RefusalCause {
	if err == nil {
		return seam.RefusalUnclassified
	}
	var value seam.TypedError
	if errors.As(err, &value) {
		return value.CauseType.Wire()
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return pointer.CauseType.Wire()
	}
	return seam.RefusalUnclassified
}

// replyRejection turns a lane rejection into a typed bridge.error reply,
// logging the Q3 fields (lane, bound, observed depth) on every rejection.
func (r *Router) replyRejection(env Envelope, rej *seam.Rejection, log *slog.Logger) {
	code := seam.CodeProtocolUnqualified
	msg := "admission rejected"
	cause := seam.RefusalUnclassified
	if rej != nil {
		code = seam.Code(rej.Code)
		msg = string(rej.Code)
		if rej.Code == seam.RejectQueueFull {
			code, msg, cause = seam.CodeAdmissionQueueFull, "legacy queue capacity rejection", seam.RefusalQueueFull
		}
		if rej.Error != nil {
			code = rej.Error.Code
			if rej.Error.Message != "" {
				msg = rej.Error.Message
			}
			if classified := rej.Error.CauseType.Wire(); classified != seam.RefusalUnclassified {
				cause = classified
			} else if mapped := refusalForCode(code); mapped != seam.RefusalUnclassified {
				cause = mapped
			}
		}
		log.Warn("bridge: lane rejection", "lane", rej.Lane, "code", rej.Code,
			"bound", rej.Bound, "observed_depth", rej.ObservedDepth, "schema_version", env.SchemaVersion)
	}
	r.replyErrorCause(env, code, msg, cause, log)
}

// post posts one outbound message and logs a post failure rather than
// propagating it: page delivery is best-effort, not a data-safety operation.
func (r *Router) post(kind string, payload any, corr string) {
	if err := r.postTo(kind, payload, corr); err != nil {
		if errors.Is(err, io.ErrClosedPipe) {
			r.log.Info("bridge.page_closed", "module", string(seam.ModuleBridge),
				"op_id", corr, "decision", "page_closed", "cause", "io.ErrClosedPipe",
				"correlation_id", corr, "kind", kind)
			return
		}
		r.log.Error("bridge: post failed", "module", string(seam.ModuleBridge),
			"correlation_id", corr, "kind", kind, "error", err.Error())
	}
}

// logRefusalContext logs a route's own context for a refusal at the same
// classification replyErrorCause uses: a receipt when the host refused a
// well-formed request because of the current state, a warning for a fault.
func logRefusalContext(log *slog.Logger, msg string, err error, fallback seam.Code, attrs ...any) {
	cause := typedRefusal(err)
	if cause == seam.RefusalUnclassified {
		cause = refusalForCode(typedCode(err, fallback))
	}
	if stateRefusals[cause] {
		log.Info(msg, append(attrs, "receipt", true)...)
		return
	}
	log.Warn(msg, attrs...)
}

// postTo posts through the page channel. A polling read's reply names the poll
// debug module as a declared argument, so the channel logs its dispatch there.
func (r *Router) postTo(kind string, payload any, corr string) error {
	if r.lanes != nil && r.lanes.IsPoll(corr) {
		if ch, ok := r.ch.(seam.ModulePageChannel); ok {
			return ch.PostToPageIn(seam.ModulePoll, kind, payload)
		}
	}
	return r.ch.PostToPage(kind, payload)
}
