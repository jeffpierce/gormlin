package message

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxTurnCauseLinks matches the foundation's bound on a cause chain.
const maxTurnCauseLinks = 8

// turnCauses holds the open turns that already carry a cause, so the cause an
// end derives from a returned error never replaces a decision's own cause
// (a refusal whose error event then failed to emit keeps the refusal). A turn
// leaves the set when it ends; diag.Unit has no getter to ask instead.
var turnCauses sync.Map // *diag.Unit -> struct{}

// turnEffects holds the open turns whose effect a decision already set to
// something send's own cleanup must keep, such as a replay that saved a
// pending decision (committed). send's cleanup would otherwise set none.
var turnEffects sync.Map // *diag.Unit -> struct{}

// setTurnCauseValue records c as the turn's cause, scrubbed by operatorCause.
// Every cause the turn carries goes through here.
func setTurnCauseValue(turn *diag.Unit, c seam.Cause) {
	if turn == nil {
		return
	}
	turn.SetCause(operatorCause(c))
	turnCauses.Store(turn, struct{}{})
}

// causeFromReturnedError gives a turn that ends on err, and has no cause of
// its own, the cause diag would derive from err, scrubbed by operatorCause.
// Without it diag derives the same cause through its tool-output redactor,
// which leaves a provider's Cookie header or token in the turn log. It also
// takes the turn out of turnCauses, so call it just before End(&err).
func causeFromReturnedError(turn *diag.Unit, err error) {
	if turn == nil {
		return
	}
	turnEffects.Delete(turn)
	if _, had := turnCauses.LoadAndDelete(turn); had || err == nil {
		return
	}
	turn.SetCause(operatorCause(returnedErrorCause(err)))
}

// endTurn ends a turn that is not ending on a returned error.
func endTurn(turn *diag.Unit) {
	turnCauses.Delete(turn)
	turnEffects.Delete(turn)
	turn.End(nil)
}

// keepTurnEffect records e as the turn's effect and keeps it through send's
// cleanup, which otherwise records none for a turn it ends.
func keepTurnEffect(turn *diag.Unit, e seam.EffectState) {
	if turn == nil {
		return
	}
	turn.SetEffect(e)
	turnEffects.Store(turn, struct{}{})
}

// settleUnkeptEffect records none unless a decision kept another effect.
func settleUnkeptEffect(turn *diag.Unit) {
	if _, kept := turnEffects.Load(turn); !kept {
		turn.SetEffect(seam.EffectNone)
	}
}

// returnedErrorCause is diag's own derivation (causeFromError): a typed error
// keeps its typed cause; any other error keeps its Go type, its text and the
// text of each wrapped error.
func returnedErrorCause(err error) seam.Cause {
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
	for next := errors.Unwrap(err); next != nil && len(c.Chain) < maxTurnCauseLinks; next = errors.Unwrap(next) {
		c.Chain = append(c.Chain, next.Error())
	}
	return c
}

// operatorCause scrubs a cause's free text with the operator-summary rule the
// dispatch receipt uses (dispatchCauseFields): a provider's error text can
// carry a Cookie header, a token or a URL's user-info, and diag's tool-output
// redactor does not remove those. Nothing is dropped; diag still bounds what
// is left.
func operatorCause(c seam.Cause) seam.Cause {
	c.Type, c.Detail = operatorText(c.Type), operatorText(c.Detail)
	chain := make([]string, len(c.Chain))
	for i, link := range c.Chain {
		chain[i] = operatorText(link)
	}
	c.Chain = chain
	return c
}

func operatorText(text string) string {
	safe, _ := diag.RedactOperatorSummary(text)
	return safe
}
