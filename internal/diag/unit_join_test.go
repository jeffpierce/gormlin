package diag

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A joined error keeps its typed cause and every branch's message in the
// chain, depth first, innermost of each branch after it.
func TestUnitJoinedErrorKeepsTypedCauseAndEveryBranch(t *testing.T) {
	typed := seam.TypedError{Code: "ERR-SYNTH-REFUSED", Message: "synthetic preflight refused",
		UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "preflight_refused"}}
	encoder := fmt.Errorf("encode body: %w", errors.New("synthetic field too long"))
	line := jsonUnit(t, func(u *Unit) error {
		return fmt.Errorf("send: %w", errors.Join(&typed, encoder))
	})
	for _, want := range []string{`"code":"ERR-SYNTH-REFUSED"`, `"type":"preflight_refused"`, `"outcome":"failed"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("typed cause lost (%s): %s", want, line)
		}
	}

	line = jsonUnit(t, func(u *Unit) error {
		return fmt.Errorf("close: %w", errors.Join(errors.New("synthetic flush failed"), encoder))
	})
	for _, want := range []string{`"synthetic flush failed`, `"encode body: synthetic field too long"`, `"synthetic field too long"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("chain lost a branch (%s): %s", want, line)
		}
	}
}

// The cause derived from a TypedError carries Gormlin's operator-safe
// Message, never the underlying provider text, whose size is recorded so its
// absence is visible. The closed-vocabulary facts are kept.
func TestUnitTypedErrorCauseOmitsTheUnderlyingMessage(t *testing.T) {
	line := jsonUnit(t, func(u *Unit) error {
		return seam.TypedError{Code: "ERR-SYNTH-REJECTED", Message: "synthetic provider rejected the request",
			UnderlyingCause: seam.UnderlyingCause{Source: "synthprovider", Type: "http_400", Reason: "invalid_request",
				ProviderStatus: "400", ProviderRequestID: "req_synth_1",
				Message: "SYNTH-PROMPT-TEXT the user's private prompt echoed back"}}
	})
	mustNotLeak(t, line, "SYNTH-PROMPT-TEXT", "private prompt")
	for _, want := range []string{`"detail":"synthetic provider rejected the request"`, `"reason=invalid_request"`,
		`"provider_status=400"`, `"provider_request_id=req_synth_1"`, `"underlying message omitted (55 bytes)"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("cause lost %s: %s", want, line)
		}
	}
}

// The derived cause and an explicit one both get the operator-summary scrub:
// a Cookie header and an AKIA-shaped key in typed text or a chain link.
func TestUnitTypedErrorTextGetsTheOperatorSummaryScrub(t *testing.T) {
	line := jsonUnit(t, func(u *Unit) error {
		return seam.TypedError{Code: "ERR-SYNTH-FAILED", Message: "upstream said Cookie: sid=SYNTH-COOKIE-13",
			UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "x",
				CauseChain: []string{"key AKIASYNTH0123456789AB rejected"}}}
	})
	mustNotLeak(t, line, "SYNTH-COOKIE-13", "AKIASYNTH0123456789AB")
}
