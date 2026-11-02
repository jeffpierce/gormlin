//go:build linux

package computeruse

import (
	"github.com/jezek/xgb/xproto"
)

const (
	symShiftL = 0xffe1
	symReturn = 0xff0d
	symTab    = 0xff09
)

// typeText types one rune at a time. A newline is Shift+Enter (balanced, as on
// Windows, so a chat box does not submit); a character the layout lacks is
// typed through a scratch key mapping that is always restored.
func (x *x11) typeText(text string) *linuxFail {
	km, f := x.loadKeymap()
	if f != nil {
		return f
	}
	shiftCode, _, ok := km.lookup(symShiftL)
	if !ok {
		return fail("unsupported_key", "the keyboard layout has no Shift key")
	}
	typed := 0
	var failure *linuxFail
	for _, r := range text {
		if failure = x.typeRune(km, shiftCode, r); failure != nil {
			break
		}
		typed++
	}
	if restore := x.restoreScratch(km); restore != nil && failure == nil {
		failure = restore
	}
	if failure != nil {
		x.releaseShift(shiftCode)
		return failEffect("partial_text_input", "typed %d of %d characters before: %s", typed, len([]rune(text)), failure.msg)
	}
	return x.sync()
}

func (x *x11) typeRune(km *keymap, shiftCode xproto.Keycode, r rune) *linuxFail {
	var sym uint32
	shifted := false
	switch r {
	case '\n':
		sym, shifted = symReturn, true
	case '\t':
		sym = symTab
	default:
		sym = runeKeysym(r)
	}
	code, needShift, found := km.lookup(sym)
	if !found {
		if f := x.bindScratch(km, sym); f != nil {
			return f
		}
		code, needShift = km.scratch, false
	} else if shifted {
		needShift = true
	}
	if needShift {
		if f := x.fake(evKeyPress, byte(shiftCode), 0, 0); f != nil {
			return f
		}
	}
	press := x.fake(evKeyPress, byte(code), 0, 0)
	release := x.fake(evKeyRelease, byte(code), 0, 0)
	var unshift *linuxFail
	if needShift {
		unshift = x.fake(evKeyRelease, byte(shiftCode), 0, 0)
	}
	for _, f := range []*linuxFail{press, release, unshift} {
		if f != nil {
			return f
		}
	}
	return nil
}

func (x *x11) releaseShift(shiftCode xproto.Keycode) {
	if f := x.fake(evKeyRelease, byte(shiftCode), 0, 0); f != nil {
		linuxTrace("shift release after failed typing also failed: %s", f.cause)
	}
}

// releaseInput undoes input a stopped session may have left held: the button of
// a click or drag, the keys of a chord, or Shift/Enter after typing.
func (x *x11) releaseInput(req Request) Response {
	var failure *linuxFail
	note := func(f *linuxFail) {
		if f != nil && failure == nil {
			failure = f
		}
	}
	switch req.ReleaseAction {
	case "click", "double_click", "right_click", "drag":
		note(x.fake(evButtonRel, buttonCode(req.Button, req.ReleaseAction), 0, 0))
	case "key":
		syms, f := chordKeysyms(req.Key)
		if f != nil {
			return f.response()
		}
		km, f := x.loadKeymap()
		if f != nil {
			return f.response()
		}
		for i := len(syms) - 1; i >= 0; i-- {
			if code, _, ok := km.lookup(syms[i]); ok {
				note(x.fake(evKeyRelease, byte(code), 0, 0))
			}
		}
	case "type_text":
		km, f := x.loadKeymap()
		if f != nil {
			return f.response()
		}
		for _, s := range []uint32{symShiftL, symReturn} {
			if code, _, ok := km.lookup(s); ok {
				note(x.fake(evKeyRelease, byte(code), 0, 0))
			}
		}
	default:
		return fail("unsupported_action", "release_input for %q", req.ReleaseAction).response()
	}
	note(x.sync())
	if failure != nil {
		linuxTrace("release_input %s failed: %s", req.ReleaseAction, failure.cause)
		return failure.response()
	}
	linuxTrace("release_input %s done", req.ReleaseAction)
	return Response{OK: true}
}
