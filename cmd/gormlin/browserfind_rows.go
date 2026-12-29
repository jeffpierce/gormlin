package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Chromium's find sees only what is in the document. A page that keeps only the
// rows near the visible part of its own scroller (a long chat) is searched by
// moving that scroller on until the text turns up (internal/browser/dom/find_rows.js).

const (
	// findRowsPoll is how often a page is asked whether it has drawn its rows:
	// about one frame.
	findRowsPoll = 16 * time.Millisecond
	// findRowsDraw is how long a page may take to draw the rows scrolled to.
	findRowsDraw = 2 * time.Second
	// findRowsEmpty is how many visible parts in a row may stay empty before the
	// search ends: the page is not loading its rows.
	findRowsEmpty = 2
	// findRowsBack is how long the way back to where the page stood may take.
	findRowsBack = 500 * time.Millisecond
)

// tabFind is one tab's search in the find bar.
type tabFind struct {
	seam.BrowserFind           // Partial is filled in from page when it is published
	search           int       // the number of what Chromium was asked last (askFind)
	page             *findPage // shared by the searches of one bar, so an answer reaches the text typed meanwhile
	searched         bool      // this text was looked for in the unloaded rows too
	// stop ends the running search through the rows and returns once it has ended; nil when none runs.
	stop func()
}

// findPage is what is known of the page a bar searches.
type findPage struct {
	probed   bool // it was asked whether it holds only a part of its rows
	unloaded bool // it does
}

// exhausted reports that the loaded part has no further match in this direction.
func (f *tabFind) exhausted(forward bool) bool {
	return f.Done && (f.Count == 0 || (forward && f.Active == f.Count) || (!forward && f.Active == 1))
}

// findRows takes one step in the page. With document set it is taken in that
// document or, as an error, not at all.
func (b *browserWiring) findRows(ctx context.Context, handle cef.Handle, document *cef.ReadContext, op, query string, forward bool) (dom.FindRowsAnswer, cef.ReadContext, error) {
	expression, err := dom.FindRowsExpression(op, query, forward)
	if err != nil {
		return dom.FindRowsAnswer{}, cef.ReadContext{}, err
	}
	result, err := b.adapter.host.ReadContextEval(quietNativeReads(ctx), handle, document, expression)
	if err != nil {
		return dom.FindRowsAnswer{}, cef.ReadContext{}, err
	}
	var answer dom.FindRowsAnswer
	return answer, result.Context, json.Unmarshal([]byte(result.Value), &answer)
}

// probeFindRows asks the page, once for each opened bar, whether the count is
// only that of the part it has loaded.
func (b *browserWiring) probeFindRows(handle cef.Handle, page *findPage) {
	ctx, cancel := context.WithTimeout(context.Background(), keyboardActionTimeout)
	defer cancel()
	answer, _, err := b.findRows(ctx, handle, nil, "probe", "", true)
	if err != nil {
		b.log.Warn("browser find could not ask for unloaded rows", "effect", "count_shown_as_whole_page", "module", string(seam.ModuleBrowser), "handle", handle, "error", err)
		return
	}
	b.mu.Lock()
	page.unloaded = answer.Partial
	b.mu.Unlock()
	b.postState()
}

// searchRows starts the search through the rows the page has not loaded. It
// goes on after the control command has returned; find.stop ends it.
func (b *browserWiring) searchRows(handle cef.Handle, find *tabFind, query string, forward bool) {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	w := &rowsWalk{b: b, handle: handle, find: find, query: query, forward: forward}
	b.mu.Lock()
	find.stop = func() { cancel(); <-ended }
	b.mu.Unlock()
	go func() {
		defer close(ended)
		defer cancel()
		started := time.Now()
		outcome, err := w.run(ctx)
		if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil && w.current() { // not when the tab was closed or left
			b.log.Warn("browser find through unloaded rows failed", "effect", "rest_of_the_page_not_searched", "module", string(seam.ModuleBrowser), "handle", handle, "error", err)
		}
		b.mu.Lock()
		find.stop, find.Searching = nil, false
		b.mu.Unlock()
		b.log.Info("browser find through unloaded rows", "module", string(seam.ModuleBrowser), "handle", handle,
			"outcome", outcome, "steps", w.steps, "elapsed_ms", time.Since(started).Milliseconds())
		b.postState()
	}()
}

// rowsWalk is one search through the unloaded rows of one document.
type rowsWalk struct {
	b        *browserWiring
	handle   cef.Handle
	find     *tabFind
	query    string
	forward  bool
	document *cef.ReadContext // the document it began in; no step is taken in another
	steps    int
}

func (w *rowsWalk) run(ctx context.Context) (string, error) {
	answer, document, err := w.b.findRows(ctx, w.handle, nil, "start", w.query, w.forward)
	if err != nil {
		return "failed", err
	}
	if !answer.Partial {
		return w.allLoaded(ctx)
	}
	w.document = &document
	unread, empty := answer.Unread, 0
	w.b.mu.Lock()
	w.find.Searching = true
	w.b.mu.Unlock()
	w.b.postState()
	// The old marks go, and with them Chromium's place in the old rows.
	if err := w.ask(ctx, "", true); err != nil {
		return "stopped", errors.Join(err, w.back())
	}
	for {
		w.steps++
		moved, err := w.step(ctx, "move")
		if err != nil {
			return "stopped", errors.Join(err, w.back())
		}
		read, err := w.poll(ctx, "read", findRowsDraw)
		if err != nil {
			return "stopped", errors.Join(err, w.back())
		}
		if read.Hit {
			w.b.mu.Lock()
			w.find.Searching = false
			w.b.mu.Unlock()
			return "found", w.ask(ctx, w.query, true) // from the caret, so it is this match
		}
		if read.Same { // no row came or went
			if err := w.back(); err != nil {
				return "failed", err
			}
			if read.Waiting { // but nothing stands where it moved to: empty space, or rows that never came
				return "nothing_came", w.goRound(ctx, true)
			}
			return w.allLoaded(ctx)
		}
		if read.Waiting {
			empty++
		} else {
			empty = 0
		}
		unread = unread || read.Waiting || read.Unread // rows that did not come in time, or a part out of reach
		if moved.Done || read.Done || empty == findRowsEmpty {
			if unread { // the matches of the loaded part are still there
				if err := w.back(); err != nil {
					return "failed", err
				}
				return "not_all_read", w.goRound(ctx, true)
			}
			w.b.mu.Lock()
			w.find.Count, w.find.Active, w.find.Done = 0, 0, true
			w.find.searched, w.find.Unread = true, false
			w.b.mu.Unlock()
			return "nowhere", w.back()
		}
	}
}

func (w *rowsWalk) allLoaded(ctx context.Context) (string, error) {
	w.b.mu.Lock()
	w.find.page.unloaded = false
	w.b.mu.Unlock()
	return "all_loaded", w.goRound(ctx, false)
}

// goRound leaves the search to Chromium, which goes round what is loaded by itself.
func (w *rowsWalk) goRound(ctx context.Context, unread bool) error {
	w.b.mu.Lock()
	w.find.Searching, w.find.Unread = false, unread
	w.b.mu.Unlock()
	return w.ask(ctx, w.query, w.forward)
}

func (w *rowsWalk) ask(ctx context.Context, query string, forward bool) error {
	_, err := w.b.askFind(ctx, w.handle, w.find, query, forward, true)
	return err
}

// back shows the row again that stood at the top when the search began. Each
// step is taken in the document the search began in, never in the next one.
func (w *rowsWalk) back() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*findRowsBack)
	defer cancel()
	_, err := w.pollAlways(ctx, "back", findRowsBack)
	_, dropErr := w.step(ctx, "drop")
	return errors.Join(err, dropErr)
}

// poll takes a step until the page has drawn what it needs, for the given time
// at most, and only while this search is the one of the tab that shows.
func (w *rowsWalk) poll(ctx context.Context, op string, within time.Duration) (dom.FindRowsAnswer, error) {
	return w.repeat(ctx, op, within, w.current)
}

func (w *rowsWalk) current() bool {
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	tab := w.b.tabs[w.handle]
	return tab != nil && tab.find == w.find && w.b.activeHandle == w.handle
}

func (w *rowsWalk) pollAlways(ctx context.Context, op string, within time.Duration) (dom.FindRowsAnswer, error) {
	return w.repeat(ctx, op, within, func() bool { return true })
}

func (w *rowsWalk) repeat(ctx context.Context, op string, within time.Duration, current func() bool) (dom.FindRowsAnswer, error) {
	limit := time.Now().Add(within)
	poll := time.NewTicker(findRowsPoll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return dom.FindRowsAnswer{}, ctx.Err()
		case <-poll.C:
		}
		if !current() {
			return dom.FindRowsAnswer{}, context.Canceled
		}
		answer, err := w.step(ctx, op)
		if err != nil || !answer.Waiting || time.Now().After(limit) {
			return answer, err
		}
	}
}

func (w *rowsWalk) step(ctx context.Context, op string) (dom.FindRowsAnswer, error) {
	answer, _, err := w.b.findRows(ctx, w.handle, w.document, op, w.query, w.forward)
	return answer, err
}
