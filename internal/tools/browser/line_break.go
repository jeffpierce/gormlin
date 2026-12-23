package browser

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// CodeInputLineBreak refuses text with a line break for a one-line field. The
// page would take the break as Enter and could submit the half-typed form.
const CodeInputLineBreak = "ERR-BROWSER-INPUT-LINE-BREAK"

// typedLineBreaks makes each CRLF, CR and LF one carriage return, the
// character a page takes as a line break; Blink ignores a typed LF.
var typedLineBreaks = strings.NewReplacer("\r\n", "\r", "\n", "\r")

// textForTarget is the text to type into target, or the refusal of a line
// break the target cannot hold. It runs before any input is sent.
func textForTarget(ctx context.Context, target Target, selector, text string) (string, error) {
	if !target.SingleLine || !strings.ContainsAny(text, "\r\n") {
		return typedLineBreaks.Replace(text), nil
	}
	execution := tools.ExecutionContextFrom(ctx)
	slog.InfoContext(ctx, "browser typing refused", "module", FamilyModule, "receipt", true, "action", "type_into_selector",
		"cause", "line_break_in_one_line_field", "operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"selector_len", len(selector), "text_len", len(text))
	return "", newError(CodeInputLineBreak, "type_into_selector", fmt.Sprintf(
		"the text has a line break and %q holds one line; nothing was typed. Send the text without line breaks; submit:true submits it.", selector), nil)
}
