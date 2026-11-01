//go:build darwin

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

// Kinds match the SHIM_MAC_NOTE_* enum in shim_presentation_mac.h.
var macContentNoteMessages = [...]string{
	1: "cef.mac.content.cursor_label_unavailable",
	2: "cef.mac.content.cursor_unavailable",
	3: "cef.mac.content.cursor_unavailable",
	4: "cef.mac.content.presentation_failed",
	5: "cef.mac.content.presentation_recovered",
}

var macContentNoteSites = [...]string{1: "set_owner", 2: "input_target", 3: "refresh", 4: "refresh", 5: "refresh"}

// The cursor sites can fire on every 250 ms native retry while a cursor stays
// unpresentable. One receipt per (kind, handle, cause) per window keeps the
// cause visible without letting a stuck decoration flood the log.
const macContentNoteWindow = 5 * time.Second

type macContentNoteKey struct {
	kind, handle int
	cause        string
}

type macContentNoteState struct {
	last       time.Time
	suppressed uint64
}

var (
	macContentNotesMu sync.Mutex
	macContentNotes   = make(map[macContentNoteKey]*macContentNoteState)
)

// goCefMacContentNote receives the Darwin content presentation failures that
// were NSLog-only (invisible to the diag log). They are WARN receipts under
// "browser"; recovery is WARN too so a WARN-filtered view shows both ends.
//
//export goCefMacContentNote
func goCefMacContentNote(kind, handle, browserID C.int, revision C.ulonglong, cause *C.char) {
	log := slog.Default()
	if h := getActiveHost(); h != nil && h.log != nil {
		log = h.log
	}
	k := int(kind)
	message, site := "cef.mac.content.note_unrecognized", rawCode("note_kind", k)
	if k > 0 && k < len(macContentNoteMessages) {
		message, site = macContentNoteMessages[k], macContentNoteSites[k]
	}
	text := "unavailable"
	if cause != nil {
		text = C.GoString(cause)
	}
	suppressed, emit := macContentNoteAdmit(macContentNoteKey{kind: k, handle: int(handle), cause: text}, time.Now())
	if !emit {
		return
	}
	args := []any{"module", moduleBrowser, "receipt", true, "site", site, "handle", int(handle),
		"browser_id", int(browserID), "geometry_revision", uint64(revision)}
	if k == 5 {
		args = append(args, "recovered_from", text, "suppressed_repeats", suppressed)
		if text == "awaiting_stage_measurement" {
			// Every new content record starts in this state; its first
			// presentation is not a recovery from a failure.
			log.Info("cef.mac.content.presentation_ready", args...)
			return
		}
		log.Warn(message, args...)
		return
	}
	log.Warn(message, append(args, "cause", text, "suppressed_repeats", suppressed)...)
}

func macContentNoteAdmit(key macContentNoteKey, now time.Time) (uint64, bool) {
	macContentNotesMu.Lock()
	defer macContentNotesMu.Unlock()
	state := macContentNotes[key]
	if state == nil {
		if len(macContentNotes) >= 256 {
			for stale, old := range macContentNotes {
				if now.Sub(old.last) >= macContentNoteWindow {
					delete(macContentNotes, stale)
				}
			}
		}
		macContentNotes[key] = &macContentNoteState{last: now}
		return 0, true
	}
	if now.Sub(state.last) < macContentNoteWindow {
		state.suppressed++
		return 0, false
	}
	suppressed := state.suppressed
	state.last, state.suppressed = now, 0
	return suppressed, true
}
