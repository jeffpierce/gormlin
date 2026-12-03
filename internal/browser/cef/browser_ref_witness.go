//go:build windows && ceftrustedinput

package cef

/*
#include "shim_internal.h"
#include "shim_browser_watch.h"

// What the closed-browser watch (shim_browser_watch.c) saw of a tab's
// browser: 0 the tab is still open, otherwise the watch's outcome. The watch
// holds the slot's own reference after close and asks has_one_ref, so a
// browser reference some callback failed to release keeps it "still
// referenced" (gormlin_bugs:588, gormlin_bugs:591). The witness holds no
// reference of its own: a second holder would make has_one_ref false for
// both.
static int ref_witness_probe(int handle) {
  if (shim_slot_get(handle) != NULL) return 0;
  return 10 + shim_browser_watch_outcome(handle);
}

// shim_ax_read.c: references the AX observer callbacks released, and how many
// of those releases freed CEF's per-call wrapper (its last reference).
extern long shim_ax_browser_refs_released, shim_ax_browser_refs_last;

static void ref_witness_ax(long* released, long* last) {
  *released = shim_ax_browser_refs_released;
  *last = shim_ax_browser_refs_last;
}
*/
import "C"

import "fmt"

// BrowserRefState is what the closed-browser watch saw of a tab's browser.
type BrowserRefState string

const (
	BrowserRefOpen    BrowserRefState = "tab_open"
	BrowserRefFreed   BrowserRefState = "closed_browser_freed"
	BrowserRefShared  BrowserRefState = "closed_still_referenced_elsewhere"
	BrowserRefKept    BrowserRefState = "closed_still_referenced_at_deadline"
	BrowserRefUnknown BrowserRefState = "closed_not_watched"
)

// BrowserRefForWitness reports what the closed-browser watch saw of handle's
// browser.
func (h *Host) BrowserRefForWitness(handle Handle) (BrowserRefState, error) {
	var state C.int
	if err := h.Do(func() error { state = C.ref_witness_probe(C.int(handle)); return nil }); err != nil {
		return "", err
	}
	switch state {
	case 0:
		return BrowserRefOpen, nil
	case 11:
		return BrowserRefShared, nil
	case 12:
		return BrowserRefFreed, nil
	case 13, 14:
		return BrowserRefKept, nil
	case 10:
		return BrowserRefUnknown, nil
	}
	return "", fmt.Errorf("browser ref witness: watch outcome %d for handle %d", int(state)-10, handle)
}

// AXBrowserRefsForWitness reports how many browser references the AX observer
// callbacks released, and how many of those releases dropped the last
// reference to CEF's wrapper: equal counts mean each callback owned the
// reference it was handed, so without its release nobody would free it.
func (h *Host) AXBrowserRefsForWitness() (released, last int, err error) {
	var r, l C.long
	err = h.Do(func() error { C.ref_witness_ax(&r, &l); return nil })
	return int(r), int(l), err
}
