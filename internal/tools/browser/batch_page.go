package browser

import (
	"context"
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

// stepLeftDocument reports that a batch step measured its target in got, another
// document than the batch's. It is false for a single call.
func stepLeftDocument(ctx context.Context, got seam.BrowserReadContext) bool {
	step, ok := batchStepFrom(ctx)
	return ok && got != step.document
}

// stepDocument is the page a batch step may run its script in, nil for a single call.
func stepDocument(ctx context.Context) *seam.BrowserReadContext {
	if step, ok := batchStepFrom(ctx); ok {
		return &step.document
	}
	return nil
}

func pageReplaced(action string) *Error {
	return newError(CodePageReplaced, action, "another document replaced the page the batch started on, so this step was not done. Read the page before acting again.", nil)
}

type batchDOM interface {
	// BatchProbe names the document shown now and says whether selector
	// matches in it: matched, missing or invalid.
	BatchProbe(ctx context.Context, selector string) (string, seam.BrowserReadContext, error)
}

// shownContext names the document the bound tab shows now.
func (f *Family) shownContext(ctx context.Context, action string) (seam.BrowserReadContext, error) {
	reader, ok := f.DOM.(batchDOM)
	if !ok {
		return seam.BrowserReadContext{}, newError(CodeTarget, action, "this browser cannot name the document it shows", nil)
	}
	_, shown, err := reader.BatchProbe(ctx, "")
	if err != nil {
		return seam.BrowserReadContext{}, newError(CodeTarget, action, "the page could not be read to tell which document it shows ("+readErrorCode(err)+"), so this was not done; it may be loading", err)
	}
	if !shown.Valid() {
		return seam.BrowserReadContext{}, newError(CodeTarget, action, "the page's document is unknown", nil)
	}
	return shown, nil
}

// confirmStepDocument is the last check before a batch step acts: the tab
// still shows the document the batch started on. After a step that went to
// another page there is none, and only a step that reads goes on.
func (f *Family) confirmStepDocument(ctx context.Context, action string) error {
	step, ok := batchStepFrom(ctx)
	if !ok || !actsOnPage(action) {
		return nil
	}
	if !step.document.Valid() {
		if !mutatingAction(action) {
			return nil
		}
		return newError(CodePageReplaced, action, "an earlier step left the page, or the page could not be named yet, so this step was not done. Read the page before acting again.", nil)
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

// awaitStepSelector waits for a batch step's selector to match. A selector
// that never does leaves the action to report its usual error.
func (f *Family) awaitStepSelector(ctx context.Context, action string, params map[string]any) error {
	selector := strings.TrimSpace(stringParam(params, "selector"))
	port, ok := f.DOM.(batchDOM)
	if !ok || selector == "" {
		return nil
	}
	switch action {
	case "click_selector", "type_into_selector", "select_option", "read_page", "measure_contrast":
	default:
		return nil // the action ignores the field
	}
	waitCtx, cancel := context.WithTimeout(ctx, batchSelectorWait)
	defer cancel()
	for {
		if state, _, _ := port.BatchProbe(waitCtx, selector); state == "matched" || state == "invalid" {
			return nil
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return &tools.NotStartedError{Message: "browser " + action + " was stopped while it waited for its selector: " + ctx.Err().Error(), Cause: ctx.Err()}
			}
			return nil
		case <-time.After(batchSelectorPoll):
		}
	}
}
