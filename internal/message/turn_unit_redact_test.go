package message

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Secrets a provider's error text can carry that diag's tool-output
// redactor leaves alone and the operator-summary rule removes.
const (
	turnCookieSecret = "sess-turn-cookie-4f9a"
	turnURLPassword  = "hunter2-turn-url"
)

func providerErrorText() string {
	return fmt.Sprintf("upstream said 401 for https://alice:%s@api.example.test/v1 (Cookie: sid=%s)", turnURLPassword, turnCookieSecret)
}

func causeText(c seam.Cause) string {
	return strings.Join(append([]string{c.Type, c.Detail}, c.Chain...), "\n")
}

func requireScrubbed(t *testing.T, where, text string) {
	t.Helper()
	for _, secret := range []string{turnCookieSecret, turnURLPassword} {
		if strings.Contains(text, secret) {
			t.Fatalf("%s still holds %q:\n%s", where, secret, text)
		}
	}
}

// The weak redactor really does leave these in, so the tests below would see
// them without the operator rule.
func TestTurnSecretsSurviveTheToolOutputRedactor(t *testing.T) {
	weak, _ := diag.RedactText(providerErrorText())
	if !strings.Contains(weak, turnCookieSecret) || !strings.Contains(weak, turnURLPassword) {
		t.Skipf("diag.RedactText now removes them: %q", weak)
	}
}

// A provider failure keeps its typed message and structured reason, while the
// arbitrary underlying message is omitted from the event and log.
func TestProviderFailureTextIsScrubbedInTheTurnCause(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{Failure: &seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation: seam.PresentationOperatorAttention, Message: "upstream refused the request.",
			UnderlyingCause: seam.UnderlyingCause{Source: "openaicompat.http", Type: "provider_rejected",
				Reason: "rejected_parameter", Message: providerErrorText()}}}, nil
	})
	if _, err := a.Send(context.Background(), cmd, &fakeSink{}); err != nil {
		t.Fatal(err)
	}
	ev := w.next(t)
	if ev.Cause.Source != "openaicompat.http" {
		t.Fatalf("turn cause = %+v; want the provider's own failure", ev.Cause)
	}
	requireScrubbed(t, "turn cause", causeText(ev.Cause))
	requireScrubbed(t, "cause_reason", field(ev, "cause_reason").String())
	if ev.Cause.Detail != "upstream refused the request." {
		t.Fatalf("turn cause detail = %q; want the safe typed message", ev.Cause.Detail)
	}
	chain := strings.Join(ev.Cause.Chain, "\n")
	if !strings.Contains(chain, "reason=rejected_parameter") || !strings.Contains(chain, fmt.Sprintf("underlying message omitted (%d bytes)", len(providerErrorText()))) {
		t.Fatalf("turn cause chain = %q; want the structured reason and omitted-message receipt", chain)
	}
	w.mu.Lock()
	logged := strings.Join(w.lines, "\n")
	w.mu.Unlock()
	observed := fmt.Sprintf("%+v\n%s", ev, logged)
	if strings.Contains(observed, "upstream said 401") {
		t.Fatalf("provider-controlled message escaped into event or log: %s", observed)
	}
}

// An untyped error a SendWork entry returns keeps its Go type and its text,
// scrubbed, instead of diag deriving it through the weak redactor.
func TestUntypedEntryErrorIsScrubbedInTheTurnCause(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	err := fmt.Errorf("prepare: %w", errors.New(providerErrorText()))
	a.endWorkEntry(context.Background(), cmd, "work_prepare", seam.WorkSendResult{}, err)
	ev := w.next(t)
	requireScrubbed(t, "turn cause", causeText(ev.Cause))
	if ev.Outcome != seam.UnitOutcomeFailed || ev.Cause.Type != "*fmt.wrapError" || len(ev.Cause.Chain) != 1 {
		t.Fatalf("entry failure = %s cause=%+v; want failed with its type and chain", ev.Outcome, ev.Cause)
	}
}

// A refusal whose cause was recorded keeps it when the send then returns a
// different error, and a turn that ended leaves no trace in the set.
func TestDecisionCauseIsNotReplacedByTheReturnedError(t *testing.T) {
	w := watchTurns(t)
	a, cmd := turnRig(t, w, completes)
	_, turn := a.startTurn(context.Background(), "", cmd)
	setTurnCauseValue(turn, seam.Cause{Source: "internal/message", Type: "decision_cause"})
	err := errors.New(providerErrorText())
	settleUnqueuedTurn(turn, err)
	turn.SetOutcome(seam.UnitOutcomeRefused)
	turn.End(&err)
	ev := w.next(t)
	if ev.Cause.Type != "decision_cause" {
		t.Fatalf("cause = %+v; want the decision's own", ev.Cause)
	}
	requireScrubbed(t, "return_error", field(ev, "return_error").String())
	if _, held := turnCauses.Load(turn); held {
		t.Fatal("an ended turn is still in turnCauses")
	}
}
