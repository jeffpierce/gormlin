package browser

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	// batchSelectorWait is how long a batch step waits for its selector to
	// match, reading the page every batchSelectorPoll.
	batchSelectorWait = 5 * time.Second
	batchSelectorPoll = 200 * time.Millisecond

	// CodePageReplaced: a new document took the place of the one the batch
	// started on, so the step was not done.
	CodePageReplaced = "ERR-BROWSER-PAGE-REPLACED"
)

// batchStep travels with one step through the registry to Dispatch. document
// is the renderer's own identity of the page the batch started on: a new
// document has a new one, a route change inside the page keeps it. (The
// browser process's DocumentIdentity also moves on a same-document address
// change, so it cannot tell the two apart.)
type batchStep struct {
	document  seam.BrowserReadContext
	actsLater bool // a later step clicks, types or runs script
}

type batchStepKey struct{}

func withBatchStep(ctx context.Context, step batchStep) context.Context {
	return context.WithValue(ctx, batchStepKey{}, step)
}

func batchStepFrom(ctx context.Context) (batchStep, bool) {
	step, ok := ctx.Value(batchStepKey{}).(batchStep)
	return step, ok
}

func batchActsLater(ctx context.Context) bool {
	step, _ := batchStepFrom(ctx)
	return step.actsLater
}

// stepLeftDocument reports that a batch step measured or ran in got, another
// document than the batch's. It is false for a single call.
func stepLeftDocument(ctx context.Context, got seam.BrowserReadContext) bool {
	step, ok := batchStepFrom(ctx)
	return ok && got != step.document
}

func pageReplaced(action string) *Error {
	return newError(CodePageReplaced, action, "another document replaced the page the batch started on, so this step was not done. Read the page before acting again.", nil)
}

// ranOnNewPage is a script step that reached the new document in the moment
// between the check and the script.
func ranOnNewPage(action string) *Error {
	return uncertainInput(newError(CodePageReplaced, action, "another document replaced the page the batch started on while this step was starting, so it ran on the new page. Read the page before acting again.", nil))
}

type batchDOM interface {
	BatchProbe(context.Context, *seam.BrowserReadContext, string) (string, seam.BrowserReadContext, error)
}

// shownContext names the document the bound tab shows now.
func (f *Family) shownContext(ctx context.Context, action string) (seam.BrowserReadContext, error) {
	reader, ok := f.DOM.(batchDOM)
	if !ok {
		return seam.BrowserReadContext{}, newError(CodeTarget, action, "this browser cannot name the document it shows", nil)
	}
	_, shown, err := reader.BatchProbe(ctx, nil, "")
	if err != nil {
		return seam.BrowserReadContext{}, newError(CodeTarget, action, "the page could not be read to tell which document it shows ("+readErrorCode(err)+"), so this was not done; it may be loading", err)
	}
	if !shown.Valid() {
		return seam.BrowserReadContext{}, newError(CodeTarget, action, "the page's document is unknown", nil)
	}
	return shown, nil
}

// confirmStepDocument is the last check before a batch step acts: the tab
// still shows the document the batch started on.
func (f *Family) confirmStepDocument(ctx context.Context, action string) error {
	if _, ok := batchStepFrom(ctx); !ok {
		return nil
	}
	shown, err := f.shownContext(ctx, action)
	if err != nil {
		return err
	}
	if stepLeftDocument(ctx, shown) {
		return pageReplaced(action)
	}
	return nil
}

// Poll only the captured DOM method in the original renderer context. A
// timeout or invalid selector leaves the action to report its usual error.
func (f *Family) awaitStepSelector(ctx context.Context, action string, params map[string]any) error {
	step, ok := batchStepFrom(ctx)
	selector := stringParam(params, "selector")
	if !ok || selector == "" {
		return nil
	}
	switch action {
	case "click_selector", "type_into_selector", "select_option":
		selector = strings.TrimSpace(selector)
	case "read_page":
	default:
		return nil // the action ignores the field
	}
	port, ok := f.DOM.(batchDOM)
	if !ok {
		return newError(CodeTarget, action, "this browser cannot check the selector", nil)
	}
	started := time.Now()
	waitCtx, cancel := context.WithTimeout(ctx, batchSelectorWait)
	defer cancel()
	for polls := 1; ; polls++ {
		state, shown, err := port.BatchProbe(waitCtx, &step.document, selector)
		outcome := ""
		switch {
		case ctx.Err() != nil:
			outcome = "stopped"
		case waitCtx.Err() != nil:
			outcome = "no_match"
		case err != nil && readErrorCode(err) == "stale_context" || err == nil && shown != step.document:
			outcome = "page_replaced"
		case err != nil:
			outcome = "read_failed"
		case state == "matched" || state == "invalid":
			outcome = state
		case state != "missing":
			outcome = "read_failed"
		}
		if outcome == "" {
			timer := time.NewTimer(batchSelectorPoll)
			select {
			case <-waitCtx.Done():
			case <-timer.C:
			}
			timer.Stop()
			if ctx.Err() == nil {
				if err := f.operatorTookOver(ctx, action); err != nil {
					return err
				}
				if err := tools.CheckExecutionOperatorGrant(ctx); err != nil {
					return err
				}
				if err := f.refuseBlockedPage(ctx, action); err != nil {
					return err
				}
			}
			continue
		}
		if polls > 1 || outcome != "matched" {
			execution := tools.ExecutionContextFrom(ctx)
			slog.InfoContext(ctx, "browser batch selector wait ended", "module", FamilyModule, "action", action,
				"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID, "outcome", outcome,
				"selector_len", len(selector), "polls", polls, "elapsed_ms", time.Since(started).Milliseconds())
		}
		if outcome == "page_replaced" {
			return pageReplaced(action)
		}
		if outcome == "read_failed" {
			return newError(CodeTarget, action, "the bound selector lookup failed ("+readErrorCode(err)+")", err)
		}
		if outcome == "stopped" {
			return &tools.NotStartedError{Message: "browser " + action + " was stopped while it waited for its selector: " + ctx.Err().Error(), Cause: ctx.Err()}
		}
		return nil
	}
}
