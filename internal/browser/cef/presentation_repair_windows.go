//go:build windows

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"image"
	"log/slog"
	"slices"
	"time"
)

// Browser presentation repair ladder for an escaped page window. The snapshot
// trace detects a page HWND outside its Browser pane (gormlin_bugs:319); this
// file asks the shell to re-measure once, judges the next pane apply, and hides
// the page if it still covers Gormlin's own controls. One episode per page: at
// most one remeasure and one hide. An episode ends on a clean Win32 readback
// (any source), on page close (the trace drops the page) or when the active
// handle changes, so a fresh escape always opens a fresh episode. After a hide
// the net re-arms only on a clean read or an active-handle change; that keeps
// the ladder's own re-apply from driving a remeasure/hide loop.
const (
	repairReapplyDeadline  = 2 * time.Second         // wait for the shell's re-apply before hiding
	repairRemeasureTimeout = 1500 * time.Millisecond // dispatch bound; reports remeasure_failed first
	repairResultDepth      = 4                       // non-blocking hand-off; a drop still hits the deadline

	repairCauseStillMismatched = "still_mismatched"
	repairCauseRemeasureFailed = "remeasure_failed"
	repairCauseNoReapply       = "no_reapply_observed"
	repairCauseReshown         = "reshown_while_escaped"
)

type repairPhase uint8

const (
	repairIdle repairPhase = iota
	repairAwaiting
	repairHidden
)

// repairStep is the action the UI-thread caller must apply natively.
type repairStep uint8

const (
	repairStepNone repairStep = iota
	repairStepRequest
	repairStepRepaired
	repairStepHide
	repairStepRehide
	repairStepEnd
)

type presentationRepairEpisode struct {
	number   uint64
	phase    repairPhase
	reasons  []string
	pane     image.Rectangle
	pageHWND uintptr
	pageRect *image.Rectangle
	visible  bool
	source   string
	started  time.Time
}

type repairRemeasureResult struct {
	handle  Handle
	episode uint64
	err     error
}

type repairDecision struct {
	step  repairStep
	cause string
}

// repairRead is one Win32 readback of the active page as the snapshot saw it.
type repairRead struct {
	handle, active   Handle
	source           string
	visible          bool
	reasons          []string
	pane             image.Rectangle
	pageHWND         uintptr
	pageRect         *image.Rectangle
	mismatch, readOK bool
	now              time.Time
}

func (p *presentationPage) endRepair() {
	p.episode.phase = repairIdle
	p.episode.reasons = nil
}

// decideRepair advances one page's episode from a single snapshot. It never
// touches native or shared state, so every state and transition is testable.
func (s *presentationTrace) decideRepair(state *presentationPage, read repairRead) repairDecision {
	episode := &state.episode
	if episode.phase != repairIdle && read.handle != read.active {
		state.endRepair()
		return repairDecision{step: repairStepEnd}
	}
	if !read.readOK {
		return repairDecision{}
	}
	if !read.mismatch {
		state.cleanHWND, state.cleanPageRect, state.cleanSeen = read.pageHWND, read.pageRect, true
		switch episode.phase {
		case repairAwaiting:
			episode.phase = repairIdle
			episode.reasons = nil
			return repairDecision{step: repairStepRepaired}
		case repairHidden:
			state.endRepair()
			return repairDecision{step: repairStepEnd}
		}
		return repairDecision{}
	}
	switch episode.phase {
	case repairAwaiting:
		episode.pageHWND, episode.pageRect = read.pageHWND, read.pageRect
		if read.source != "pane_apply" {
			// Only the shell's own re-apply judges the repair; a stale source is
			// not evidence that the re-apply failed.
			return repairDecision{}
		}
		episode.phase = repairHidden
		return repairDecision{step: repairStepHide, cause: repairCauseStillMismatched}
	case repairHidden:
		// A visible apply re-showed a page that is still escaped: hide it again,
		// without another remeasure (no loop: a hide never causes an apply). A
		// clean read or an active-handle change re-arms the net.
		if slices.Contains(read.reasons, "page_covers_shell_chrome") {
			return repairDecision{step: repairStepRehide, cause: repairCauseReshown}
		}
		return repairDecision{}
	}
	if read.handle != read.active || !read.visible ||
		!(slices.Contains(read.reasons, "page_window_outside_pane") || slices.Contains(read.reasons, "page_covers_shell_chrome")) {
		return repairDecision{}
	}
	episode.number++
	episode.phase = repairAwaiting
	episode.reasons = append([]string(nil), read.reasons...)
	episode.pane = read.pane
	episode.pageHWND = read.pageHWND
	episode.pageRect = read.pageRect
	episode.visible = read.visible
	episode.source = read.source
	episode.started = read.now
	return repairDecision{step: repairStepRequest}
}

// expireRepair is the deadline check run from the pump's existing flush cadence:
// it ends an episode whose page stopped being active and hides a page whose
// awaited re-apply never arrived.
func (s *presentationTrace) expireRepair(state *presentationPage, handle Handle, now time.Time) repairDecision {
	episode := &state.episode
	if episode.phase == repairIdle {
		return repairDecision{}
	}
	if handle != s.active {
		state.endRepair()
		return repairDecision{step: repairStepEnd}
	}
	if episode.phase == repairAwaiting && !now.Before(episode.started.Add(repairReapplyDeadline)) {
		episode.phase = repairHidden
		return repairDecision{step: repairStepHide, cause: repairCauseNoReapply}
	}
	return repairDecision{}
}

// settleRepair consumes one remeasure outcome; a failed dispatch escalates at once.
func (s *presentationTrace) settleRepair(state *presentationPage, result repairRemeasureResult) repairDecision {
	if state == nil || result.err == nil || state.episode.phase != repairAwaiting || state.episode.number != result.episode {
		return repairDecision{}
	}
	state.episode.phase = repairHidden
	return repairDecision{step: repairStepHide, cause: repairCauseRemeasureFailed}
}

// cleanLogFields reports the clean-read history for a mismatch snapshot, so the
// next escape can be attributed to a replaced or a resized page window.
func (p *presentationPage) cleanLogFields(page observedPresentationWindow, mismatch bool) []any {
	if !mismatch {
		return nil
	}
	var previous *image.Rectangle
	if p.cleanSeen {
		previous = p.cleanPageRect
	}
	return []any{
		"previous_clean_hwnd", p.cleanHWND,
		"previous_clean_page_rect", previous,
		"clean_seen", p.cleanSeen,
		"hwnd_changed", p.cleanSeen && page.HWND != p.cleanHWND,
	}
}

// observePresentation is the snapshot hook: it records the clean-read history
// and advances the repair ladder. UI thread only.
func (s *presentationTrace) observePresentation(log *slog.Logger, handle Handle, request presentationRequest, pane image.Rectangle, page observedPresentationWindow, state *presentationPage, reasons []string, mismatch, readOK bool) []any {
	extra := state.cleanLogFields(page, mismatch)
	decision := s.decideRepair(state, repairRead{
		handle: handle, active: s.active, source: request.source, visible: request.visible,
		reasons: reasons, pane: pane, pageHWND: page.HWND, pageRect: page.Window,
		mismatch: mismatch, readOK: readOK, now: time.Now(),
	})
	s.applyRepair(log, handle, state, decision, request.source, nil)
	return extra
}

// repairTick drains remeasure outcomes and enforces the deadline from the pump's
// existing flush cadence. UI thread only; it never blocks.
func (s *presentationTrace) repairTick(log *slog.Logger) {
	for {
		select {
		case result := <-s.repairs:
			state := s.pages[result.handle]
			decision := s.settleRepair(state, result)
			if decision.step == repairStepNone {
				log.Debug("browser presentation repair result ignored", "module", moduleBrowser, "receipt", true,
					"handle", result.handle, "episode", result.episode, "page_known", state != nil, "error", result.err,
					"cause", "episode_not_awaiting_or_remeasure_succeeded")
			}
			s.applyRepair(log, result.handle, state, decision, "", result.err)
		default:
			now := time.Now()
			for handle, state := range s.pages {
				decision := s.expireRepair(state, handle, now)
				s.applyRepair(log, handle, state, decision, "", nil)
			}
			return
		}
	}
}

func (s *presentationTrace) applyRepair(log *slog.Logger, handle Handle, state *presentationPage, decision repairDecision, source string, causeErr error) {
	if state == nil || decision.step == repairStepNone {
		return
	}
	episode := &state.episode
	switch decision.step {
	case repairStepRequest:
		log.Info("browser presentation repair requested", "module", moduleBrowser, "receipt", true,
			"handle", handle, "episode", episode.number, "reasons", episode.reasons,
			"page_hwnd", episode.pageHWND, "page_rect", episode.pageRect,
			"requested_pane_rect", episode.pane, "source", episode.source)
		if err := s.dispatchRemeasure(log, handle, episode.number); err != nil {
			failed := repairRemeasureResult{handle: handle, episode: episode.number, err: err}
			s.applyRepair(log, handle, state, s.settleRepair(state, failed), "", err)
		}
	case repairStepRepaired:
		log.Info("browser presentation repaired", "module", moduleBrowser, "receipt", true,
			"handle", handle, "episode", episode.number,
			"elapsed_ms", time.Since(episode.started).Milliseconds(),
			"page_hwnd_before", episode.pageHWND, "page_hwnd_after", state.cleanHWND,
			"judged_by_source", source)
	case repairStepHide:
		// Hide the page synchronously so the shell's own controls stay reachable
		// even when the next pane apply never comes.
		C.shim_show(C.int(handle), 0)
		args := []any{"module", moduleBrowser, "receipt", true,
			"handle", handle, "episode", episode.number, "cause", decision.cause,
			"page_hwnd", episode.pageHWND, "page_rect", episode.pageRect,
			"requested_pane_rect", episode.pane, "pane_visible_requested", episode.visible,
			"source", episode.source, "reasons", episode.reasons,
			"effect", "browser_pane_blank_until_next_tab_switch_or_resize"}
		if causeErr != nil {
			args = append(args, "error", causeErr)
		}
		log.Warn("browser page hidden to keep shell reachable", args...)
	case repairStepRehide:
		C.shim_show(C.int(handle), 0)
		log.Debug("browser page hidden again to keep shell reachable", "module", moduleBrowser, "receipt", true,
			"handle", handle, "episode", episode.number, "cause", decision.cause, "source", source)
	case repairStepEnd:
		log.Debug("browser presentation repair episode ended", "module", moduleBrowser, "receipt", true,
			"handle", handle, "episode", episode.number)
	}
}
