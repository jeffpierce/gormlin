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
	// findRowsBack is how long the way back to where the page stood may take.
	findRowsBack = 500 * time.Millisecond
)

// tabFind is one tab's search in the find bar.
type tabFind struct {
	seam.BrowserFind
	search   int  // the number of what Chromium was asked last (askFind)
	probed   bool // the page was asked whether it holds only a part of its rows
	unloaded bool // it does; Partial says so until this text was looked for everywhere
	// stop ends the running search through the rows and returns once it has ended; nil when none runs.
	stop func()
}

// exhausted reports that the loaded part has no further match in this direction.
func (f *tabFind) exhausted(forward bool) bool {
	return f.Done && (f.Count == 0 || (forward && f.Active == f.Count) || (!forward && f.Active == 1))
}

func (b *browserWiring) findRows(ctx context.Context, handle cef.Handle, op, query string, forward bool) (dom.FindRowsAnswer, error) {
	expression, err := dom.FindRowsExpression(op, query, forward)
	if err != nil {
		return dom.FindRowsAnswer{}, err
	}
	result, err := b.adapter.host.ReadContextEval(quietNativeReads(ctx), handle, nil, expression)
	if err != nil {
		return dom.FindRowsAnswer{}, err
	}
	var answer dom.FindRowsAnswer
	return answer, json.Unmarshal([]byte(result.Value), &answer)
}

// probeFindRows asks the page, once for each search in the bar, whether the
// count is only that of the part it has loaded.
func (b *browserWiring) probeFindRows(handle cef.Handle, find *tabFind) {
	ctx, cancel := context.WithTimeout(context.Background(), keyboardActionTimeout)
	defer cancel()
	answer, err := b.findRows(ctx, handle, "probe", "", true)
	if err != nil {
		b.log.Warn("browser find could not ask for unloaded rows", "effect", "count_shown_as_whole_page", "module", string(seam.ModuleBrowser), "handle", handle, "error", err)
		return
	}
	b.mu.Lock()
	find.Partial, find.unloaded = answer.Partial, answer.Partial
	b.mu.Unlock()
	b.postState()
}

// searchRows starts the search through the rows the page has not loaded. It
// goes on after the control command has returned; find.stop ends it.
func (b *browserWiring) searchRows(handle cef.Handle, find *tabFind, query string, forward bool) {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	b.mu.Lock()
	find.stop = func() { cancel(); <-ended }
	b.mu.Unlock()
	go func() {
		defer close(ended)
		defer cancel()
		started, steps := time.Now(), 0
		outcome, err := b.walkRows(ctx, handle, find, query, forward, &steps)
		if err != nil && ctx.Err() == nil {
			b.log.Warn("browser find through unloaded rows failed", "effect", "rest_of_the_page_not_searched", "module", string(seam.ModuleBrowser), "handle", handle, "error", err)
		}
		b.mu.Lock()
		find.stop, find.Searching = nil, false
		b.mu.Unlock()
		b.log.Info("browser find through unloaded rows", "module", string(seam.ModuleBrowser), "handle", handle,
			"outcome", outcome, "steps", steps, "elapsed_ms", time.Since(started).Milliseconds())
		b.postState()
	}()
}

func (b *browserWiring) walkRows(ctx context.Context, handle cef.Handle, find *tabFind, query string, forward bool, steps *int) (string, error) {
	ask := func(query string, forward bool) error {
		_, err := b.askFind(ctx, handle, find, query, forward, true)
		return err
	}
	answer, err := b.findRows(ctx, handle, "start", query, forward)
	if err != nil {
		return "failed", err
	}
	if !answer.Partial { // everything is loaded: Chromium goes round by itself
		b.setFind(func() { find.Partial, find.unloaded = false, false })
		return "all_loaded", ask(query, forward)
	}
	b.setFind(func() { find.Partial, find.unloaded, find.Searching = true, true, true })
	b.postState()
	// The old marks go, and with them Chromium's place in the old rows.
	if err := ask("", true); err != nil {
		return "failed", err
	}
	back := func(outcome string, err error) (string, error) {
		restore, cancel := context.WithTimeout(context.Background(), keyboardActionTimeout)
		defer cancel()
		_, backErr := b.pollRows(restore, handle, "back", query, forward, findRowsBack)
		_, dropErr := b.findRows(restore, handle, "drop", query, forward)
		return outcome, errors.Join(err, backErr, dropErr)
	}
	for {
		*steps++
		moved, err := b.findRows(ctx, handle, "move", query, forward)
		if err != nil {
			return back("stopped", err)
		}
		read, err := b.pollRows(ctx, handle, "read", query, forward, findRowsDraw)
		if err != nil {
			return back("stopped", err)
		}
		if read.Hit {
			b.setFind(func() { find.Searching = false })
			return "found", ask(query, true) // from the caret, so it is this match
		}
		if *steps == 1 && read.Empty {
			// Nothing was drawn where nothing stood: an ordinary page with an empty stretch.
			b.setFind(func() { find.Partial, find.unloaded, find.Searching = false, false, false })
			if _, err := back("", nil); err != nil {
				return "failed", err
			}
			return "all_loaded", ask(query, forward)
		}
		if moved.Done || read.Done {
			b.setFind(func() { find.Partial, find.Count, find.Active, find.Done = false, 0, 0, true })
			return back("nowhere", nil)
		}
	}
}

// pollRows calls a step until the page has drawn what it needs. A stretch that
// stays empty is passed over after the given time.
func (b *browserWiring) pollRows(ctx context.Context, handle cef.Handle, op, query string, forward bool, within time.Duration) (dom.FindRowsAnswer, error) {
	limit := time.Now().Add(within)
	poll := time.NewTicker(findRowsPoll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return dom.FindRowsAnswer{}, ctx.Err()
		case <-poll.C:
		}
		answer, err := b.findRows(ctx, handle, op, query, forward)
		if err != nil || !answer.Waiting || time.Now().After(limit) {
			return answer, err
		}
	}
}

func (b *browserWiring) setFind(change func()) {
	b.mu.Lock()
	change()
	b.mu.Unlock()
}
