package browser

import (
	"context"
	"fmt"
	"strings"
)

// CodeOperatorTookOver: the person used the browser (a toolbar click, a
// keyboard shortcut, a tab change, a page-menu new tab, a dialog answer) while this operation was driving it, so the page
// may not be the one the agent last read. The action was not done; the next
// call goes ahead once the agent has re-read.
const CodeOperatorTookOver = "operator_took_over"

// TakeOperatorMark takes, once, the mark the person's browser control left
// for the calling operation. refused tells the owner whether this call is
// being turned away (an action) or goes on (a read). nil: no person shares
// this browser (a worker's headless one).
type TakeOperatorMark func(ctx context.Context, action string, refused bool) (control string, taken bool)

// operatorTookOver turns the mark into this call's result: an action is not
// done and says why in plain words; a read goes on, since it is the re-read.
func (f *Family) operatorTookOver(ctx context.Context, action string) error {
	if f.TakeOperatorMark == nil {
		return nil
	}
	// A batch's read is no re-read: the agent sees it only after the later
	// steps have acted, so it is turned away with them.
	refused := mutatingAction(action) || batchActsLater(ctx)
	control, taken := f.TakeOperatorMark(ctx, action, refused)
	if !taken || !refused {
		return nil
	}
	return newError(CodeOperatorTookOver, action, fmt.Sprintf(
		"The person used the browser (%s) while you were driving it, so this %s was not done. Re-read the page before acting.",
		strings.ReplaceAll(control, "_", " "), action), nil)
}
