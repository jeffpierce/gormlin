//go:build linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"log/slog"
	"sync"
	"time"
)

type closeObservation struct {
	log    *slog.Logger
	phase  int
	handle int
	detail int
	when   time.Time
}

var (
	closeObservationQueue = make(chan closeObservation, 32)
	closeObservationStart sync.Once
)

//export goCefLinuxCloseObservation
func goCefLinuxCloseObservation(phase, handle, detail C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	p, hd, d := int(phase), int(handle), int(detail)
	if p == 1 || p == 4 {
		h.beginNativeCloseAdmission()
		h.closeAttemptSeq.Add(1)
		select {
		case h.closeAttemptWake <- struct{}{}:
		default:
		}
	}
	if p == 2 || p == 3 {
		h.reopenNativeCloseAdmission()
	}
	closeObservationStart.Do(func() {
		go func() {
			for observation := range closeObservationQueue {
				logCloseObservation(observation)
			}
		}()
	})
	select {
	case closeObservationQueue <- closeObservation{log: h.log, phase: p, handle: hd, detail: d, when: time.Now().UTC()}:
	default:
	}
}

func logCloseObservation(observation closeObservation) {
	h, phase, handle, detail := observation.log, observation.phase, observation.handle, observation.detail
	switch phase {
	case 1:
		h.Info("cef.views.close_deferred", "module", moduleBrowser,
			"receipt", true, "live_content_handles", detail, "observed_at", observation.when.Format(time.RFC3339Nano))
	case 2:
		reason := "native_child_close_unverified"
		switch int(detail) {
		case 1:
			reason = "display_or_child_identity_unavailable"
		case 2:
			reason = "child_not_direct_shell_child"
		case 3:
			reason = "child_destroy_not_observed"
		case 4:
			reason = "shell_child_tree_unavailable"
		}
		h.Error("cef.close.child_teardown_failed", "module", moduleBrowser,
			"receipt", false, "handle", handle, "cause", reason, "observed_at", observation.when.Format(time.RFC3339Nano))
	case 3:
		reason := "cef_ui_task_post_failed"
		switch int(detail) {
		case 1:
			reason = "cef_ui_task_runner_unavailable"
		case 2:
			reason = "cef_ui_task_allocation_failed"
		}
		h.Error("cef.views.close_resume_failed", "module", moduleBrowser,
			"receipt", false, "cause", reason, "observed_at", observation.when.Format(time.RFC3339Nano))
	case 4:
		h.Info("cef.views.close_accepted", "module", moduleBrowser,
			"receipt", true, "observed_at", observation.when.Format(time.RFC3339Nano))
	case 5:
		h.Info("cef.views.close_resume_posted", "module", moduleBrowser,
			"receipt", true, "observed_at", observation.when.Format(time.RFC3339Nano))
	case 6:
		disposition := "shell_close_requested"
		switch detail {
		case 1:
			disposition = "close_no_longer_pending"
		case 2:
			disposition = "content_remains"
		case 3:
			disposition = "shell_window_unavailable"
		}
		h.Info("cef.views.close_resume_executed", "module", moduleBrowser,
			"receipt", true, "disposition", disposition, "observed_at", observation.when.Format(time.RFC3339Nano))
	case 7:
		h.Info("cef.views.close_resume_requested", "module", moduleBrowser,
			"receipt", true, "observed_at", observation.when.Format(time.RFC3339Nano))
	}
}
