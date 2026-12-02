//go:build windows && ceftrustedinput

package cef

/*
#include "shim_internal.h"

// One extra reference a witness holds on a content browser. Once the tab has
// closed (its slot is freed), cef_base_ref_counted_t.has_one_ref is true only
// when this is the last reference anywhere: CEF's own references are gone and
// no callback kept one. A browser reference a callback failed to release keeps
// it false (gormlin_bugs:588).
#define REF_WITNESS_SLOTS 4
static cef_browser_t* ref_witness_held[REF_WITNESS_SLOTS];

static int ref_witness_hold(int handle) {
  cef_browser_t* browser = shim_table_get(handle);
  if (browser == NULL) return -1;
  for (int i = 0; i < REF_WITNESS_SLOTS; i++) {
    if (ref_witness_held[i] != NULL) continue;
    browser->base.add_ref(&browser->base);
    ref_witness_held[i] = browser;
    return i;
  }
  return -2;
}

// -1 no such hold; 0 the tab is still open; 1 closed and only the witness
// holds the browser; 2 closed and something else still holds it.
static int ref_witness_probe(int index, int handle) {
  if (index < 0 || index >= REF_WITNESS_SLOTS || ref_witness_held[index] == NULL) return -1;
  if (shim_slot_get(handle) != NULL) return 0;
  cef_base_ref_counted_t* base = &ref_witness_held[index]->base;
  return base->has_one_ref(base) ? 1 : 2;
}

// shim_ax_read.c: references the AX observer callbacks released, and how many
// of those releases freed CEF's per-call wrapper (its last reference).
extern long shim_ax_browser_refs_released, shim_ax_browser_refs_last;

static void ref_witness_ax(long* released, long* last) {
  *released = shim_ax_browser_refs_released;
  *last = shim_ax_browser_refs_last;
}

static void ref_witness_release(int index) {
  if (index < 0 || index >= REF_WITNESS_SLOTS || ref_witness_held[index] == NULL) return;
  cef_browser_t* browser = ref_witness_held[index];
  ref_witness_held[index] = NULL;
  browser->base.release(&browser->base);
}
*/
import "C"

import "fmt"

// BrowserRefState is what a witness hold sees of its browser.
type BrowserRefState string

const (
	BrowserRefOpen   BrowserRefState = "tab_open"
	BrowserRefSole   BrowserRefState = "closed_only_witness_holds_it"
	BrowserRefShared BrowserRefState = "closed_still_referenced_elsewhere"
)

// HoldBrowserRefForWitness keeps one extra reference on handle's browser
// until ReleaseBrowserRefForWitness. Release it before the host shuts down.
func (h *Host) HoldBrowserRefForWitness(handle Handle) (int, error) {
	var index C.int
	err := h.Do(func() error {
		index = C.ref_witness_hold(C.int(handle))
		if index < 0 {
			return fmt.Errorf("browser ref witness: hold on handle %d refused (%d)", handle, int(index))
		}
		return nil
	})
	return int(index), err
}

// BrowserRefForWitness reports whether anything besides the witness still
// holds the browser of a closed tab.
func (h *Host) BrowserRefForWitness(index int, handle Handle) (BrowserRefState, error) {
	var state C.int
	if err := h.Do(func() error { state = C.ref_witness_probe(C.int(index), C.int(handle)); return nil }); err != nil {
		return "", err
	}
	switch state {
	case 0:
		return BrowserRefOpen, nil
	case 1:
		return BrowserRefSole, nil
	case 2:
		return BrowserRefShared, nil
	}
	return "", fmt.Errorf("browser ref witness: no hold %d", index)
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

// ReleaseBrowserRefForWitness drops the witness reference.
func (h *Host) ReleaseBrowserRefForWitness(index int) error {
	return h.Do(func() error { C.ref_witness_release(C.int(index)); return nil })
}
