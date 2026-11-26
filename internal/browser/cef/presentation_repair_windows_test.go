//go:build windows

package cef

import (
	"errors"
	"image"
	"testing"
	"time"
)

const repairTestHandle Handle = 7

func repairTestRead(mismatch bool, source string) repairRead {
	return repairRead{
		handle: repairTestHandle, active: repairTestHandle, source: source, visible: true,
		reasons: []string{"page_window_outside_pane", "page_covers_shell_chrome"},
		pane:    image.Rect(1, 245, 899, 1156), pageHWND: 203430,
		pageRect: rectPointer(image.Rect(0, 0, 900, 1157)),
		mismatch: mismatch, readOK: true, now: time.Unix(1_800_000_000, 0),
	}
}

func repairTestAwaiting(t *testing.T) (*presentationTrace, *presentationPage) {
	t.Helper()
	trace := &presentationTrace{active: repairTestHandle}
	state := &presentationPage{}
	if got := trace.decideRepair(state, repairTestRead(true, "navigation_commit")); got.step != repairStepRequest {
		t.Fatalf("start step = %v, want request", got.step)
	}
	return trace, state
}

func repairTestHidden(t *testing.T) (*presentationTrace, *presentationPage) {
	t.Helper()
	trace, state := repairTestAwaiting(t)
	if got := trace.decideRepair(state, repairTestRead(true, "pane_apply")); got.step != repairStepHide || got.cause != repairCauseStillMismatched {
		t.Fatalf("judgement step = %v cause = %q, want hide still_mismatched", got.step, got.cause)
	}
	return trace, state
}

func TestPresentationRepairHidesOnceAfterPaneApply(t *testing.T) {
	trace, state := repairTestAwaiting(t)
	if state.episode.phase != repairAwaiting || state.episode.number != 1 {
		t.Fatalf("episode = %+v, want awaiting episode 1", state.episode)
	}
	// A stale source is not the re-apply; it must not judge the repair.
	if got := trace.decideRepair(state, repairTestRead(true, "navigation_commit")); got.step != repairStepNone {
		t.Fatalf("stale mismatch step = %v, want none", got.step)
	}
	if got := trace.decideRepair(state, repairTestRead(true, "pane_apply")); got.step != repairStepHide || got.cause != repairCauseStillMismatched {
		t.Fatalf("pane apply judgement = %+v, want hide still_mismatched", got)
	}
	// While the page stays hidden (outside the pane, not covering the shell),
	// a repeat mismatch does nothing: no second remeasure, no second WARN.
	hiddenRead := repairTestRead(true, "pane_apply")
	hiddenRead.reasons = []string{"page_window_outside_pane"}
	if got := trace.decideRepair(state, hiddenRead); got.step != repairStepNone {
		t.Fatalf("hidden repeat mismatch step = %v, want none", got.step)
	}
	// A visible apply re-showed it while still escaped: hide again, same
	// episode, no new remeasure request.
	if got := trace.decideRepair(state, repairTestRead(true, "pane_apply")); got.step != repairStepRehide || got.cause != repairCauseReshown {
		t.Fatalf("re-shown escape = %+v, want rehide reshown_while_escaped", got)
	}
	if state.episode.phase != repairHidden || state.episode.number != 1 {
		t.Fatalf("after rehide episode = %+v, want hidden episode 1", state.episode)
	}
}

func TestPresentationRepairRearmsAfterHiddenClean(t *testing.T) {
	trace, state := repairTestHidden(t)
	// The page was re-shown by a later apply and reads clean: the episode ends
	// and the net is armed again.
	if got := trace.decideRepair(state, repairTestRead(false, "pane_apply")); got.step != repairStepEnd {
		t.Fatalf("clean after hide = %+v, want end", got)
	}
	if state.episode.phase != repairIdle || !state.cleanSeen {
		t.Fatalf("episode = %+v cleanSeen = %t, want idle with clean read", state.episode, state.cleanSeen)
	}
	// A fresh escape must open a fresh episode and escalate again.
	if got := trace.decideRepair(state, repairTestRead(true, "navigation_commit")); got.step != repairStepRequest || state.episode.number != 2 {
		t.Fatalf("re-escape = %+v episode %d, want request episode 2", got, state.episode.number)
	}
	if got := trace.decideRepair(state, repairTestRead(true, "pane_apply")); got.step != repairStepHide {
		t.Fatalf("re-escape judgement = %+v, want hide", got)
	}
}

func TestPresentationRepairHiddenEndsOnActiveHandleChange(t *testing.T) {
	trace, state := repairTestHidden(t)
	read := repairTestRead(true, "pane_apply")
	read.active = 8
	if got := trace.decideRepair(state, read); got.step != repairStepEnd {
		t.Fatalf("active change = %+v, want end", got)
	}
	if state.episode.phase != repairIdle {
		t.Fatalf("phase = %v, want idle", state.episode.phase)
	}
	// While the page is inactive no episode starts.
	if got := trace.decideRepair(state, read); got.step != repairStepNone {
		t.Fatalf("inactive mismatch = %+v, want none", got)
	}
	read.active = repairTestHandle
	if got := trace.decideRepair(state, read); got.step != repairStepRequest {
		t.Fatalf("reactivated mismatch = %+v, want request", got)
	}
}

func TestPresentationRepairAwaitingCleanReportsRepaired(t *testing.T) {
	trace, state := repairTestAwaiting(t)
	if got := trace.decideRepair(state, repairTestRead(false, "pane_apply")); got.step != repairStepRepaired {
		t.Fatalf("clean awaiting = %+v, want repaired", got)
	}
	if state.episode.phase != repairIdle || state.episode.number != 1 {
		t.Fatalf("episode = %+v, want idle episode 1 retained for the receipt", state.episode)
	}
}

func TestPresentationRepairStartRequiresActiveVisibleEscape(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*repairRead)
	}{
		{"inactive", func(r *repairRead) { r.active = 8 }},
		{"pane hidden", func(r *repairRead) { r.visible = false }},
		{"unrelated reasons", func(r *repairRead) { r.reasons = []string{"shell_hidden"} }},
		{"failed read", func(r *repairRead) { r.readOK = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := &presentationTrace{active: repairTestHandle}
			state := &presentationPage{}
			read := repairTestRead(true, "navigation_commit")
			tc.mutate(&read)
			if got := trace.decideRepair(state, read); got.step != repairStepNone {
				t.Fatalf("step = %+v, want none", got)
			}
			if state.episode.phase != repairIdle {
				t.Fatalf("phase = %v, want idle", state.episode.phase)
			}
		})
	}
}

func TestPresentationRepairDeadlineHidesWithoutReapply(t *testing.T) {
	trace, state := repairTestAwaiting(t)
	started := state.episode.started
	if got := trace.expireRepair(state, repairTestHandle, started.Add(repairReapplyDeadline-time.Millisecond)); got.step != repairStepNone {
		t.Fatalf("early deadline = %+v, want none", got)
	}
	if got := trace.expireRepair(state, repairTestHandle, started.Add(repairReapplyDeadline)); got.step != repairStepHide || got.cause != repairCauseNoReapply {
		t.Fatalf("deadline = %+v, want hide no_reapply_observed", got)
	}
	if got := trace.expireRepair(state, repairTestHandle, started.Add(time.Hour)); got.step != repairStepNone {
		t.Fatalf("repeat deadline = %+v, want none", got)
	}
}

func TestPresentationRepairRemeasureFailureHides(t *testing.T) {
	trace, state := repairTestAwaiting(t)
	result := repairRemeasureResult{handle: repairTestHandle, episode: state.episode.number, err: errors.New("shell unreachable")}
	if got := trace.settleRepair(state, result); got.step != repairStepHide || got.cause != repairCauseRemeasureFailed {
		t.Fatalf("failed remeasure = %+v, want hide remeasure_failed", got)
	}
	// A stale or successful result must not hide.
	if got := trace.settleRepair(state, result); got.step != repairStepNone {
		t.Fatalf("repeat result = %+v, want none", got)
	}
	fresh := &presentationPage{}
	fresh.episode.phase = repairAwaiting
	if got := trace.settleRepair(fresh, repairRemeasureResult{handle: repairTestHandle, episode: fresh.episode.number}); got.step != repairStepNone {
		t.Fatalf("successful remeasure = %+v, want none", got)
	}
}

func TestPresentationRepairCleanHistoryFields(t *testing.T) {
	state := &presentationPage{}
	page := observedPresentationWindow{HWND: 42}
	fields := state.cleanLogFields(page, true)
	if len(fields) != 8 || fields[1] != uintptr(0) || fields[5] != false || fields[7] != false {
		t.Fatalf("fields before any clean read = %v, want zero hwnd/clean_seen/hwnd_changed", fields)
	}
	clean := rectPointer(image.Rect(1, 245, 899, 1156))
	state.cleanHWND, state.cleanPageRect, state.cleanSeen = 42, clean, true
	fields = state.cleanLogFields(observedPresentationWindow{HWND: 77}, true)
	if fields[1] != uintptr(42) || fields[3] != clean || fields[5] != true || fields[7] != true {
		t.Fatalf("fields after replacement = %v, want old hwnd 42, rect, clean_seen, hwnd_changed", fields)
	}
	if extra := state.cleanLogFields(observedPresentationWindow{HWND: 77}, false); extra != nil {
		t.Fatalf("clean snapshot extras = %v, want nil", extra)
	}
}
