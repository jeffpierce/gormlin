package toolperm

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/askuser"
)

type ExactKind string

const (
	ExactSend   ExactKind = "send_as_operator"
	ExactDelete ExactKind = "delete_outside_project"
)

// ExactEffect describes the actual host-resolved operation, not a model's
// summary of its intentions. A reviewed send includes all recipients (with
// their To/Cc/Bcc roles as applicable) and all effect-bearing message fields.
type ExactEffect struct {
	Kind                                          ExactKind
	Connector, Account, From, Tool, SchemaVersion string
	RetryAfterUncertain                           bool
	Recipients                                    []string
	Content                                       string
	Paths                                         []string
}

func (e ExactEffect) display() (string, string, error) {
	var b strings.Builder
	// Quote values to make whitespace, control characters and field-like
	// message text distinguishable from the host's question metadata.
	add := func(label, value string) bool {
		if len(value) > askuser.MaxExactEffectBytes || !utf8.ValidString(value) {
			return false
		}
		fmt.Fprintf(&b, "%s: %q\n", label, value)
		return b.Len() <= askuser.MaxExactEffectBytes
	}
	addSendLine := func(label, value string) bool {
		if len(value) > askuser.MaxExactEffectBytes || !utf8.ValidString(value) {
			return false
		}
		fmt.Fprintf(&b, "%s: %s\n", label, visibleSendText(value, false))
		return b.Len() <= askuser.MaxExactEffectBytes
	}
	invalid := fmt.Errorf("ERR-EXACT-APPROVAL-DISPLAY: The complete action could not be shown for approval. It was not run.")
	switch e.Kind {
	case ExactSend:
		if e.Connector == "" || e.Account == "" || e.Tool == "" || e.SchemaVersion == "" || len(e.Recipients) == 0 || len(e.Paths) != 0 ||
			len(e.From) > askuser.MaxExactEffectBytes || !utf8.ValidString(e.From) || !utf8.ValidString(e.Account) ||
			len(e.Account) > askuser.MaxExactEffectBytes {
			return "", "", invalid
		}
		if e.From == "" {
			fmt.Fprintf(&b, "Sends as: %s\n", visibleSendText(e.Account, false))
		} else {
			fmt.Fprintf(&b, "Sends as: %s, From: %s\n", visibleSendText(e.Account, false), visibleSendText(e.From, false))
		}
		if !addSendLine("Connector", e.Connector) || !addSendLine("Tool", e.Tool) || !addSendLine("Reviewed schema", e.SchemaVersion) {
			return "", "", invalid
		}
		b.WriteString("Recipients:\n")
		for _, value := range e.Recipients {
			if value == "" || len(value) > askuser.MaxExactEffectBytes || !utf8.ValidString(value) {
				return "", "", invalid
			}
			fmt.Fprintf(&b, "  %s\n", visibleSendText(value, false))
			if b.Len() > askuser.MaxExactEffectBytes {
				return "", "", invalid
			}
		}
		if len(e.Content) > askuser.MaxExactEffectBytes || !utf8.ValidString(e.Content) {
			return "", "", invalid
		}
		b.WriteByte('\n')
		if e.RetryAfterUncertain {
			b.WriteString("An earlier attempt may already have gone out. Approving sends it again.\n\n")
		}
		for _, line := range strings.Split(visibleSendText(e.Content, true), "\n") {
			fmt.Fprintf(&b, "  %s\n", line)
			if b.Len() > askuser.MaxExactEffectBytes {
				return "", "", invalid
			}
		}
		return "Approve this message?", b.String(), nil
	case ExactDelete:
		if len(e.Paths) == 0 || e.Connector != "" || e.Account != "" || e.From != "" || e.RetryAfterUncertain || e.Tool != "" || e.SchemaVersion != "" || len(e.Recipients) != 0 || e.Content != "" {
			return "", "", invalid
		}
		for _, value := range e.Paths {
			if value == "" || !add("Path to delete", value) {
				return "", "", invalid
			}
		}
		return "Approve deleting these paths?", b.String(), nil
	}
	return "", "", invalid
}

// Preserve readable text while exposing control and invisible formatting
// characters that could make a separate line or recipient appear hidden.
func visibleSendText(value string, multiline bool) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r == '\n' && multiline:
			b.WriteRune(r)
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029':
			fmt.Fprintf(&b, "[U+%04X]", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ApproveExactly consumes one operator answer for one invocation. Callers
// must run only the frozen effect they presented and must not retry the effect
// after an uncertain outcome. An interrupted or evicted question never yields
// an approval on replay; replay outside the live receipt window requires a new
// explicit answer.
func (a *Authority) ApproveExactly(ctx context.Context, identity askuser.Identity, effect ExactEffect, recheck func(context.Context) error) error {
	cause := "approved"
	code := ""
	defer func() {
		a.log.InfoContext(ctx, "exact effect approval settled", "module", "tools", "receipt", true,
			"operation_id", identity.OperationID, "tool_call_id", identity.ToolCallID,
			"kind", string(effect.Kind), "cause", cause, "code", code)
	}()
	if recheck == nil {
		cause, code = "recheck_unavailable", "ERR-EXACT-APPROVAL-UNAVAILABLE"
		return fmt.Errorf("ERR-EXACT-APPROVAL-UNAVAILABLE: This action could not be checked. It was not run.")
	}
	title, display, err := effect.display()
	if err != nil {
		cause, code = "effect_not_displayable", "ERR-EXACT-APPROVAL-DISPLAY"
		return err
	}
	reply, err := a.deps.Questions.WaitExact(ctx, identity, title, display)
	if err != nil {
		cause = "question_unavailable"
		switch prefix, _, _ := strings.Cut(err.Error(), ":"); prefix {
		case "ERR-EXACT-APPROVAL-IDENTITY", "ERR-EXACT-APPROVAL-DISPLAY", "ERR-EXACT-APPROVAL-REPLAY",
			"ERR-EXACT-APPROVAL-CHANGED", "ERR-EXACT-APPROVAL-BUSY":
			code = prefix
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		cause = "approval_interrupted"
		return err
	}
	if reply.Outcome != askuser.OutcomeSelected || len(reply.Selected) != 1 || reply.Selected[0] != 0 {
		cause, code = "operator_did_not_approve", "ERR-EXACT-APPROVAL-DENIED"
		return fmt.Errorf("ERR-EXACT-APPROVAL-DENIED: The operator did not approve this action. It was not run.")
	}
	if err := recheck(ctx); err != nil {
		cause = "effect_recheck_refused"
		return err
	}
	if err := ctx.Err(); err != nil {
		cause = "approval_interrupted"
		return err
	}
	return nil
}
