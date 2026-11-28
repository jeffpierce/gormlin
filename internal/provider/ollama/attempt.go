package ollama

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnitKindAttempt is the unit_kind of one Dispatch: the one /api/chat request,
// from its preflight through the decoded reply. A refusal before anything is
// sent ends the same unit with effect_state none.
const UnitKindAttempt = "provider.ollama.attempt"

// UnitKindPrepare is the unit_kind of the reads that come before the chat
// request: the model inventory, its show facts, relay status and the context
// window plan. Its read-only GETs write their own provider.read.attempt events.
const UnitKindPrepare = "provider.ollama.prepare"

// UnitKindLoadProbe is the unit_kind of the empty /api/chat that loads the
// model at the planned num_ctx before the real request is sent.
const UnitKindLoadProbe = "provider.ollama.load_probe"

// UnitKindReachability is the unit_kind of the bare GET / that tells a refused
// turn whether the connection to Ollama opened at all.
const UnitKindReachability = "provider.ollama.reachability"

// UnitKindMetadata is the unit_kind of one metadata read (GET /api/tags,
// /api/ps, /api/status; POST /api/show), settled after its body is read and
// decoded. A GET's wire attempts (readhttp) are its children.
const UnitKindMetadata = "provider.ollama.metadata"

// note folds slog-style key/value pairs into u's fields under prefix, so a
// helper that used to build a log line's attributes now builds event fields.
// The old "receipt" and "module" markers are not facts and are skipped.
func note(u *diag.Unit, prefix string, kv ...any) {
	for i := 0; i+1 < len(kv); i += 2 {
		key, ok := kv[i].(string)
		if !ok || key == "receipt" || key == "module" {
			continue
		}
		if prefix != "" {
			key = prefix + "." + key
		}
		u.Set(key, kv[i+1])
	}
}

// adapterCause names err by its own cause: the wire TypedError when there is
// one, otherwise the adapter's DispatchCause (Error, HTTPError, ResponseError).
// Ollama's own reason text never reaches the event (it can echo the prompt):
// the typed error contributes its Gormlin sentence and bounded facts, and an
// adapter error its durableDetail. The joined error text stays in the chain;
// every adapter error's Error() is Gormlin-authored.
func adapterCause(err error, phase seam.Phase) (seam.Cause, bool) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		c := provider.DurableCause(typed)
		if c.Phase == "" {
			c.Phase = phase
		}
		return withChain(c, err), true
	}
	var named interface{ DispatchCause() seam.UnderlyingCause }
	if !errors.As(err, &named) {
		return seam.Cause{}, false
	}
	dc := named.DispatchCause()
	c := seam.Cause{Source: dc.Source, Type: dc.Type, Phase: phase, Detail: dc.Message}
	var durable interface{ durableDetail() string }
	if errors.As(err, &durable) {
		c.Detail = durable.durableDetail()
	}
	if dc.Reason != "" && dc.Reason != dc.Type {
		c.Type = dc.Type + ":" + dc.Reason
	}
	return withChain(c, err), true
}

func withChain(c seam.Cause, err error) seam.Cause {
	if text := err.Error(); text != c.Detail {
		c.Chain = append(c.Chain, text)
	}
	return c
}

// setCause records err's adapter cause on u when it has one; otherwise the
// unit derives the cause from err itself when it ends.
func setCause(u *diag.Unit, err error, phase seam.Phase) {
	if c, ok := adapterCause(err, phase); ok {
		u.SetCause(c)
	}
}

// markActionable marks u's end as one an operator must act on when err
// carries a presentation that asks for operator attention (a remedy in
// Admin or the Ollama app). Other refusals follow the log floor.
func markActionable(u *diag.Unit, err error) {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Presentation == seam.PresentationOperatorAttention {
		u.MarkOperatorActionable()
	}
}
