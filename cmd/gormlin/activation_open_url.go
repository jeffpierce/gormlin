package main

// activation_open_url.go -- the default-browser half of the activation relay.
//
// When Gormlin is the operating system's browser, a clicked link reaches it as a
// target: in argv of a second process (Windows, Linux), which the single-instance
// route forwards here, or as an Apple event inside this process (macOS). Either
// way it ends in one place: validated, then opened in a NEW tab of this host's
// Browser, with the window brought forward. Receipts name the scheme and host
// only; the full address is never logged here.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/defaultbrowser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// pendingTargetLimit bounds targets held until the Browser is composed.
const pendingTargetLimit = 8

// openTargetDeadline bounds one tab creation.
const openTargetDeadline = 20 * time.Second

// openTargetFunc opens an accepted address in a new tab and returns its id.
type openTargetFunc func(ctx context.Context, url string) (tabID string, err error)

type heldTarget struct{ source, raw string }

// BindBrowser hands the relay the Browser's tab opener and releases every target
// held since boot, in arrival order.
func (r *activationRelay) BindBrowser(open openTargetFunc) {
	if r == nil || open == nil {
		return
	}
	r.mu.Lock()
	r.openTarget = open
	held := r.pendingTargets
	r.pendingTargets = nil
	r.mu.Unlock()
	r.log.Info("default browser route bound", "module", string(seam.ModuleBrowser), "receipt", true, "released", len(held))
	for _, target := range held {
		go r.openTargetNow(target.source, target.raw)
	}
}

// deliverTarget judges one target and opens it, or holds it until the Browser
// is bound. A refusal is a receipt with its cause, never a silent drop.
func (r *activationRelay) deliverTarget(source, raw string) {
	target, err := defaultbrowser.Classify(raw)
	scheme, host := target.Scheme, target.Host
	if refusal, isRefusal := err.(*defaultbrowser.RefusalError); isRefusal {
		scheme = refusal.Scheme
	}
	r.log.Info("url_open_requested", "module", string(seam.ModuleBrowser), "receipt", true,
		"source", source, "scheme", scheme, "host", host, "accepted", err == nil)
	if err != nil {
		r.log.Warn("url_open_refused", "effect", "no_tab_opened", "module", string(seam.ModuleBrowser), "receipt", true,
			"source", source, "scheme", scheme, "cause", defaultbrowser.CauseOf(err))
		return
	}
	r.mu.Lock()
	if r.openTarget == nil {
		if len(r.pendingTargets) >= pendingTargetLimit {
			r.mu.Unlock()
			r.log.Warn("url_open_queue_full", "effect", "new_target_not_queued", "module", string(seam.ModuleBrowser),
				"receipt", true, "source", source, "cause", "browser_not_composed", "queue_capacity", pendingTargetLimit)
			return
		}
		r.pendingTargets = append(r.pendingTargets, heldTarget{source, raw})
		held := len(r.pendingTargets)
		r.mu.Unlock()
		r.log.Info("url_open_held", "module", string(seam.ModuleBrowser), "receipt", true,
			"source", source, "scheme", scheme, "host", host, "held", held, "cause", "browser_not_composed")
		return
	}
	r.mu.Unlock()
	go r.openTargetNow(source, raw)
}

func (r *activationRelay) openTargetNow(source, raw string) {
	target, err := defaultbrowser.Classify(raw)
	if err != nil {
		return // judged once already in deliverTarget
	}
	r.mu.Lock()
	open := r.openTarget
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.ctx, openTargetDeadline)
	defer cancel()
	tabID, err := open(ctx, target.URL)
	if err != nil {
		r.log.Warn("url_open_failed", "effect", "no_tab_opened", "module", string(seam.ModuleBrowser), "receipt", true,
			"source", source, "scheme", target.Scheme, "host", target.Host, "error", err.Error())
		return
	}
	r.log.Info("opened_tab", "module", string(seam.ModuleBrowser), "receipt", true,
		"source", source, "scheme", target.Scheme, "host", target.Host, "tab_id", tabID)
	r.resolve(nil, singleinstance.FocusPayload) // bring the window forward; logs its own receipt
}

// deliverForwarded is the pipe listener's entry: a second launch handed this
// primary a payload. A forwarded link also records that it crossed over.
func (r *activationRelay) deliverForwarded(payload string) {
	if payload == restartInstancePayload {
		select {
		case r.restart <- struct{}{}:
			r.log.Info("app.restart.requested", "module", "singleinstance", "receipt", true,
				"decision", "orderly_quit_requested")
			recordExitShuttingDown("restart_requested", true) // asked for, not finished: only the end of the shutdown writes clean
		default:
			r.log.Info("app.restart.requested", "module", "singleinstance", "receipt", true,
				"decision", "quit_already_queued")
		}
		return
	}
	if raw, isTarget := singleinstance.OpenURLTarget(payload); isTarget {
		r.log.Info("forwarded_to_running_instance", "module", string(seam.ModuleBrowser), "receipt", true,
			"source", defaultbrowser.SourceForwarded, "payload_bytes", len(payload))
		r.deliverTarget(defaultbrowser.SourceForwarded, raw)
		return
	}
	r.Deliver(payload)
}
