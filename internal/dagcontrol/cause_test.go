package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The old cause was fmt %T: an untyped error became "*errors.errorString" and
// what went wrong was dropped. The typed cause keeps the message and the chain.
func TestCauseOfKeepsAnUntypedErrorsMessageAndChain(t *testing.T) {
	inner := errors.New("disk is full")
	err := fmt.Errorf("save run: %w", inner)
	c := causeOf(err)
	if c.Source != "go" || c.Type != "*fmt.wrapError" || c.Detail != "save run: disk is full" {
		t.Fatalf("cause = %+v", c)
	}
	if len(c.Chain) != 1 || c.Chain[0] != "disk is full" {
		t.Fatalf("chain = %#v", c.Chain)
	}
	if got := causeKey(err); got != "go:*fmt.wrapError" {
		t.Fatalf("key = %q", got)
	}
	if got := causeOf(context.DeadlineExceeded); got.Source != "context" || got.Type != "deadline_exceeded" {
		t.Fatalf("deadline cause = %+v", got)
	}
	if !causeOf(nil).IsZero() {
		t.Fatal("a nil error has a cause")
	}
}

func TestCauseOfProjectsATypedErrorThroughWrapping(t *testing.T) {
	typed := seam.TypedError{Code: seam.CodeDAGConflict, Phase: "validation", Retryability: "never", Message: "stale",
		UnderlyingCause: seam.UnderlyingCause{Source: "dag", Type: "attempt_stale", Message: "attempt moved", CauseChain: []string{"a", "b"}}}
	err := fmt.Errorf("control: %w", typed)
	c := causeOf(err)
	// Since #6 at 7cd9d34 the typed cause keeps the error's own message and
	// names the underlying message only by size, never its text.
	if c.Code != seam.CodeDAGConflict || c.Type != "attempt_stale" || c.Detail != "stale" || len(c.Chain) != 3 ||
		c.Chain[2] != "underlying message omitted (13 bytes)" || strings.Contains(fmt.Sprint(c.Chain), "attempt moved") {
		t.Fatalf("cause = %+v", c)
	}
	if got := causeKey(err); got != string(seam.CodeDAGConflict)+":attempt_stale" {
		t.Fatalf("key = %q", got)
	}
	if !refusal(err) || refusal(errors.New("disk is full")) {
		t.Fatal("refusal classification is wrong")
	}
}

// A credential in a cause is redacted before the text is cut, so a cut can
// never leave a key fragment the redactor no longer recognizes.
func TestCauseAttrRedactsBeforeItBounds(t *testing.T) {
	secret := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456789012345678"
	long := strings.Repeat("x", causeDetailBytes-20) + " " + secret
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("t", causeAttr(errors.New(long)))
	out := buf.String()
	if strings.Contains(out, "sk-ant-api03-abc") || strings.Contains(out, "abcdefghijklmnop") {
		t.Fatalf("credential leaked: %s", out)
	}
	if !strings.Contains(out, "cause.detail=") || !strings.Contains(out, "cause.type=*errors.errorString") {
		t.Fatalf("cause group missing: %s", out)
	}
	if got := safeCauseText(strings.Repeat("é", 400), 101); len(got) > 101+len("…") {
		t.Fatalf("bounded text is %d bytes", len(got))
	}
}
