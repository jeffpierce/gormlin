package dagcontrol

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bounds on a cause written into a legacy log line. The unit event bounds and
// redacts its own cause (diag/unit_cause.go); these lines are not unit events.
const (
	causeDetailBytes = 512
	causeChainLinks  = 8
	causeChainBytes  = 256
)

// causeOf is the typed cause of err. A TypedError anywhere in the chain is
// projected whole (code, source, type, phase, retryability, underlying message,
// cause chain). Any other error keeps its Go type, its message and its unwrap
// chain: the type alone (the old fmt %T cause) said "*errors.errorString" and
// dropped what went wrong.
func causeOf(err error) seam.Cause {
	if err == nil {
		return seam.Cause{}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return seam.CauseFromTypedError(typed)
	}
	c := seam.Cause{Source: "go", Type: fmt.Sprintf("%T", err), Detail: err.Error()}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		c.Source, c.Type = "context", "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		c.Source, c.Type, c.Code = "context", "canceled", seam.CodeCancelled
	}
	for next := errors.Unwrap(err); next != nil && len(c.Chain) < causeChainLinks; next = errors.Unwrap(next) {
		c.Chain = append(c.Chain, next.Error())
	}
	return c
}

// causeKey is a stable short key for err: code:type for a typed error,
// source:type otherwise. It decides whether a failure is the same as the last
// one (hold episodes, transition keys); it is never the whole cause.
func causeKey(err error) string {
	c := causeOf(err)
	if c.Code != "" {
		return string(c.Code) + ":" + c.Type
	}
	return c.Source + ":" + c.Type
}

// causeAttr writes err's typed cause as one "cause" group on a log line.
func causeAttr(err error) slog.Attr { return causeGroup("cause", err) }

// causeGroup writes err's typed cause as one group under key. Free text is
// redacted, then bounded. A nil err writes an empty group, which slog omits.
func causeGroup(key string, err error) slog.Attr {
	c := causeOf(err)
	attrs := []any{}
	add := func(key, value string, bound int) {
		if value == "" {
			return
		}
		if bound > 0 {
			value = safeCauseText(value, bound)
		}
		attrs = append(attrs, slog.String(key, value))
	}
	add("code", string(c.Code), 0)
	add("source", c.Source, 0)
	add("type", c.Type, causeChainBytes)
	add("phase", string(c.Phase), 0)
	add("retryability", string(c.Retryability), 0)
	add("detail", c.Detail, causeDetailBytes)
	if len(c.Chain) > 0 {
		chain := make([]string, 0, len(c.Chain))
		for i, link := range c.Chain {
			if i == causeChainLinks {
				break
			}
			chain = append(chain, safeCauseText(link, causeChainBytes))
		}
		attrs = append(attrs, slog.Any("chain", chain))
	}
	return slog.Group(key, attrs...)
}

// safeCauseText redacts credentials, then cuts to n bytes. Redaction runs
// before the cut so a cut can never leave a key fragment the redactor misses.
func safeCauseText(s string, n int) string {
	if len(s) > 8*n {
		s = s[:8*n]
	}
	safe, _ := diag.RedactText(s)
	if len(safe) <= n {
		return safe
	}
	cut := n
	for cut > 0 && (safe[cut]&0xC0) == 0x80 {
		cut--
	}
	return safe[:cut] + "…"
}

// refusal reports whether err is the authority declining the command as
// asked (invalid, conflicting, held, stale), as opposed to failing to do it.
// A held error that says the store's own write could not be confirmed is
// not a refusal: the write may have landed (see unconfirmedWrite).
func refusal(err error) bool {
	var typed seam.TypedError
	if !errors.As(err, &typed) || unconfirmedWrite(err) {
		return false
	}
	switch typed.Code {
	case seam.CodeDAGInvalid, seam.CodeDAGConflict, seam.CodeDAGHeld, seam.CodeGenerationStale, seam.CodeConfigStale:
		return true
	}
	return false
}

// unconfirmedWrites are the dag store's causes for a write that entered
// persistence and could not be read back (dag/run_write_disposition.go,
// dag/admit_reservation_failure.go).
var unconfirmedWrites = map[string]bool{"run_write_unconfirmed": true, "run_catalog_unconfirmed": true, "run_write_capacity": true}

// unconfirmedWrite reports whether any typed error anywhere in err's tree
// says the store attempted a write it could not confirm. The whole tree is
// walked: the store joins that hold with its cause, so the first typed error
// errors.As finds need not be the one that says so.
func unconfirmedWrite(err error) bool { return unconfirmedWriteAt(err, 0) }

func unconfirmedWriteAt(err error, depth int) bool {
	if err == nil || depth > 32 {
		return false
	}
	switch typed := err.(type) {
	case seam.TypedError:
		if unconfirmedWrites[typed.UnderlyingCause.Type] {
			return true
		}
	case *seam.TypedError:
		if typed != nil && unconfirmedWrites[typed.UnderlyingCause.Type] {
			return true
		}
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, e := range wrapped.Unwrap() {
			if unconfirmedWriteAt(e, depth+1) {
				return true
			}
		}
	case interface{ Unwrap() error }:
		return unconfirmedWriteAt(wrapped.Unwrap(), depth+1)
	}
	return false
}
