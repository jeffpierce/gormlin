//go:build linux

package computeruse

import (
	"encoding/binary"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jezek/xgb/xproto"
)

// injectingProp is a root-window property the helper sets while it injects an
// Escape key, so the operator-Escape watcher in the host (linux_indicator_stop.go)
// can tell the helper's synthetic Escape from the operator's. It is the X11
// counterpart of the Windows InputMarker in the hook's extra-info field.
const (
	injectingProp  = "GORMLIN_CU_INJECTING"
	injectingGrace = 150 * time.Millisecond
)

var namedKeysyms = map[string]uint32{
	"ENTER": 0xff0d, "ESC": 0xff1b, "ESCAPE": 0xff1b, "TAB": 0xff09, "SPACE": 0x20, "BACKSPACE": 0xff08,
	"DELETE": 0xffff, "UP": 0xff52, "DOWN": 0xff54, "LEFT": 0xff51, "RIGHT": 0xff53, "HOME": 0xff50,
	"END": 0xff57, "PAGEUP": 0xff55, "PAGEDOWN": 0xff56, "CTRL": 0xffe3, "CONTROL": 0xffe3,
	"ALT": 0xffe9, "SHIFT": 0xffe1, "WIN": 0xffeb,
}

// chordKeysyms parses "CTRL+SHIFT+A" into keysyms; letters and digits are the
// physical (unshifted) key, matching the Windows key vocabulary.
func chordKeysyms(chord string) ([]uint32, *linuxFail) {
	var out []uint32
	for _, part := range strings.Split(chord, "+") {
		if len(out) >= 8 {
			return nil, fail("unsupported_key", "chord %q has more than 8 keys", chord)
		}
		name := strings.ToUpper(part)
		if sym, ok := namedKeysyms[name]; ok {
			out = append(out, sym)
			continue
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(name, "F")); err == nil && strings.HasPrefix(name, "F") && n >= 1 && n <= 24 {
			out = append(out, 0xffbe+uint32(n-1))
			continue
		}
		if len(part) == 1 && (part[0] >= 'a' && part[0] <= 'z' || part[0] >= 'A' && part[0] <= 'Z' || part[0] >= '0' && part[0] <= '9') {
			out = append(out, uint32(strings.ToLower(part)[0]))
			continue
		}
		return nil, fail("unsupported_key", "key %q in chord %q is not a supported key name", part, chord)
	}
	if len(out) == 0 {
		return nil, fail("unsupported_key", "empty key chord")
	}
	return out, nil
}

type keymap struct {
	min      xproto.Keycode
	per      int
	syms     []xproto.Keysym
	scratch  xproto.Keycode
	original []xproto.Keysym
}

func (x *x11) loadKeymap() (*keymap, *linuxFail) {
	setup := xproto.Setup(x.c)
	count := byte(setup.MaxKeycode - setup.MinKeycode + 1)
	reply, err := xproto.GetKeyboardMapping(x.c, setup.MinKeycode, count).Reply()
	if err != nil {
		return nil, fail("x11_keymap_failed", "reading the keyboard mapping: %v", err)
	}
	return &keymap{min: setup.MinKeycode, per: int(reply.KeysymsPerKeycode), syms: reply.Keysyms, scratch: setup.MaxKeycode}, nil
}

// lookup finds the key producing sym in column 0 (plain) or column 1 (shifted).
func (k *keymap) lookup(sym uint32) (code xproto.Keycode, shift, ok bool) {
	for col := 0; col < 2 && col < k.per; col++ {
		for i := 0; i+col < len(k.syms); i += k.per {
			if uint32(k.syms[i+col]) == sym {
				return k.min + xproto.Keycode(i/k.per), col == 1, true
			}
		}
	}
	return 0, false, false
}

func runeKeysym(r rune) uint32 {
	if r >= 0x20 && r <= 0x7e || r >= 0xa0 && r <= 0xff {
		return uint32(r)
	}
	return 0x01000000 + uint32(r)
}

// bindScratch temporarily maps sym onto the highest keycode so a character the
// layout lacks can still be typed; restoreScratch undoes it.
func (x *x11) bindScratch(k *keymap, sym uint32) *linuxFail {
	idx := int(k.scratch-k.min) * k.per
	k.original = append([]xproto.Keysym(nil), k.syms[idx:idx+k.per]...)
	bound := make([]xproto.Keysym, k.per)
	bound[0] = xproto.Keysym(sym)
	if x.recovery == nil {
		return fail("input_recovery_missing", "scratch mapping requires recovery journal")
	}
	x.recovery.Code = byte(k.scratch)
	x.recovery.Original = k.original
	x.recovery.Bound = bound
	if f := x.saveRecovery(); f != nil {
		return f
	}
	if err := xproto.ChangeKeyboardMappingChecked(x.c, 1, k.scratch, byte(k.per), bound).Check(); err != nil {
		return fail("x11_keymap_failed", "binding keysym %#x to a scratch key: %v", sym, err)
	}
	return x.sync()
}

func (x *x11) restoreScratch(k *keymap) *linuxFail {
	if k.original == nil {
		return nil
	}
	current, readErr := xproto.GetKeyboardMapping(x.c, k.scratch, 1).Reply()
	if readErr != nil {
		return failEffect("partial_text_input", "reading scratch mapping before restore: %v", readErr)
	}
	if x.recovery == nil || (!slices.Equal(current.Keysyms, k.original) && !slices.Equal(current.Keysyms, x.recovery.Bound)) {
		return failEffect("partial_text_input", "scratch mapping changed independently; recovery retained")
	}
	err := xproto.ChangeKeyboardMappingChecked(x.c, 1, k.scratch, byte(k.per), k.original).Check()
	if err != nil {
		return failEffect("partial_text_input", "restoring the scratch key mapping: %v", err)
	}
	k.original = nil
	if x.recovery != nil {
		x.recovery.Original = nil
		x.recovery.Bound = nil
		return x.saveRecovery()
	}
	return nil
}

// markInjecting sets or clears the Escape marker. Clearing waits out the
// grace period so the watcher reads the marker before it disappears.
func (x *x11) markInjecting(on bool) *linuxFail {
	a, f := x.atom(injectingProp)
	if f != nil {
		return f
	}
	if on {
		expiry := make([]byte, 8)
		binary.LittleEndian.PutUint64(expiry, uint64(time.Now().Add(2*time.Second).UnixMilli()))
		expiry = append(expiry, []byte(x.recoveryID)...)
		err := xproto.ChangePropertyChecked(x.c, xproto.PropModeReplace, x.root, a, xproto.AtomCardinal, 8, uint32(len(expiry)), expiry).Check()
		if err != nil {
			return fail("x11_property_failed", "marking injected Escape: %v", err)
		}
		return nil
	}
	time.Sleep(injectingGrace)
	marker, readFailure := x.prop(x.root, injectingProp)
	if readFailure != nil {
		return readFailure
	}
	if marker == nil {
		return nil
	}
	if len(marker.Value) >= 8 && string(marker.Value[8:]) != x.recoveryID {
		return nil
	}
	if err := xproto.DeletePropertyChecked(x.c, x.root, a).Check(); err != nil {
		return fail("x11_property_failed", "clearing injected Escape mark: %v", err)
	}
	return nil
}
