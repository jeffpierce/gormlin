package main

import browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"

// Terminal channels are retained facts. Check them in priority order before
// and after the bounded select, rather than randomly choosing an old prompt.
func applyToolTabCloseTerminal(req *tabCloseRequest, r *browsertools.TabChangeReceipt) bool {
	select {
	case <-req.closed:
		r.Outcome, r.ErrorCode, r.Error = "done", "", ""
		return true
	default:
	}
	select {
	case <-req.declined:
		r.Outcome, r.ErrorCode, r.Error = "rejected", "close_declined", "The page's Leave this page? dialog was answered Stay; the tab stays open."
		return true
	default:
	}
	select {
	case <-req.failed:
		r.Outcome, r.ErrorCode, r.Error = "rejected", "close_not_started", "The native close was refused before it started; the tab stays open."
		return true
	default:
	}
	return false
}
