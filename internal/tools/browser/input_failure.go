package browser

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// EffectUncertain says some input may have reached the page before the action
// failed, so the call's unit event records an unknown effect, never the
// observed one an ordinary tool error implies (tools.EffectUncertain). An
// error this one wraps can also say so.
func (e *Error) EffectUncertain() bool {
	if e == nil {
		return false
	}
	if e.Uncertain {
		return true
	}
	var inner tools.EffectUncertain
	return errors.As(e.Cause, &inner) && inner.EffectUncertain()
}

func uncertainInput(e *Error) *Error {
	e.Uncertain = true
	return e
}

// readbackFailure is typed input whose value could not be read back: the keys
// went out, but what the field now holds is unknown, so the call's effect is
// unknown rather than committed. The model still reads the result as is.
func readbackFailure(result actionResult) *tools.Failure {
	if result.ReadbackStatus != "failed" {
		return nil
	}
	code := result.ReadbackErrorCode
	if code == "" {
		code = "unknown"
	}
	return &tools.Failure{Kind: tools.FailureTool, Effect: seam.EffectUnknown, Cause: seam.Cause{
		Source: "internal/tools/browser", Type: "input_readback_failed", Detail: "readback error code " + code}}
}

// scrollReadbackFailure is a scroll whose wheel went out but whose readback
// failed or was cancelled: whether the page moved is unknown, so the call's
// effect is unknown rather than committed.
func scrollReadbackFailure(cause, code string) *tools.Failure {
	return &tools.Failure{Kind: tools.FailureTool, Effect: seam.EffectUnknown, Cause: seam.Cause{
		Source: "internal/tools/browser", Type: label(cause), Detail: "scroll readback error code " + label(code)}}
}

// pageChangedWhileTyping is input the host did not send because the tab shows
// another document than the measured one. It says how much of the text went
// out; it is nil for any other cause.
func pageChangedWhileTyping(err error, sent int, text string) *Error {
	var refused interface{ RefusalCode() string }
	if !errors.As(err, &refused) || refused.RefusalCode() != "input_document_changed" {
		return nil
	}
	total := utf8.RuneCountInString(text)
	rest := "the rest was not sent"
	if sent == total {
		rest = "Enter was not sent"
	}
	return uncertainInput(newError(CodeInputRefused, "type_into_selector", fmt.Sprintf(
		"The page changed: %d of %d characters were sent, %s. Read the page before acting again.", sent, total, rest), err))
}
