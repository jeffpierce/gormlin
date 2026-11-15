//go:build linux

package computeruse

import (
	"encoding/binary"
	"github.com/jezek/xgb/xproto"
	"time"
)

// escapeModifiers are plain Escape with and without Caps Lock and Num Lock,
// so Alt-Escape and similar window-manager bindings stay with their owners.
var escapeModifiers = []uint16{0, xproto.ModMaskLock, xproto.ModMask2, xproto.ModMaskLock | xproto.ModMask2}

const (
	symEscape      = 0xff1b
	replayKeyboard = 5
)

// grabEscape grabs Escape on the root with a synchronous keyboard mode, so
// every Escape press reaches the indicator first and is then replayed to the
// application that would have received it (X11 has no passive global key
// observer in the core protocol). The grab is released when the indicator hides.
func grabEscape(x *x11) *linuxFail {
	km, f := x.loadKeymap()
	if f != nil {
		return f
	}
	code, _, ok := km.lookup(symEscape)
	if !ok {
		return fail("x11_keymap_failed", "the keyboard layout has no Escape key")
	}
	for _, mods := range escapeModifiers {
		err := xproto.GrabKeyChecked(x.c, false, x.root, mods, code, xproto.GrabModeAsync, xproto.GrabModeSync).Check()
		if err != nil {
			return fail("escape_grab_failed", "grabbing Escape (modifiers %#x) for the operator revoke: %v", mods, err)
		}
	}
	return nil
}

func releaseEscape(x *x11) {
	km, f := x.loadKeymap()
	if f != nil {
		return
	}
	if code, _, ok := km.lookup(symEscape); ok {
		for _, mods := range escapeModifiers {
			_ = xproto.UngrabKeyChecked(x.c, code, x.root, mods).Check()
		}
	}
}

// injected reports whether the helper marked the Escape it is injecting
// (linux_keys.go markInjecting), so only the operator's own Escape revokes.
func (x *x11) injected() bool {
	reply, f := x.prop(x.root, injectingProp)
	if f != nil || reply == nil {
		return false
	}
	// One event consumes the marker. A killed worker cannot suppress Escape forever.
	a, af := x.atom(injectingProp)
	if af == nil {
		_ = xproto.DeletePropertyChecked(x.c, x.root, a).Check()
	}
	if reply.Format != 8 || len(reply.Value) < 9 || len(reply.Value) > 1024 {
		return false
	}
	expiry := int64(binary.LittleEndian.Uint64(reply.Value))
	now := time.Now().UnixMilli()
	return expiry >= now && expiry-now <= 2000
}

// events runs until the display connection closes (Hide).
func (i *nativeIndicator) events(x *x11, win xproto.Window, done chan struct{}) {
	defer close(done)
	for {
		ev, err := x.c.WaitForEvent()
		if ev == nil && err == nil {
			return
		}
		switch e := ev.(type) {
		case xproto.ExposeEvent:
			i.mu.Lock()
			if i.visible && i.win == win {
				i.draw()
			}
			i.mu.Unlock()
		case xproto.ButtonPressEvent:
			if int(e.EventX) >= indicatorWidth-stopButtonWidth {
				linuxTrace("indicator Stop clicked")
				i.requestStop("operator_stop")
			}
		case xproto.KeyPressEvent:
			synthetic := x.injected()
			_ = xproto.AllowEventsChecked(x.c, replayKeyboard, 0).Check()
			if synthetic {
				linuxTrace("Escape from the computer-use helper ignored")
				continue
			}
			linuxTrace("operator Escape")
			i.requestStop("operator_escape")
		}
	}
}

func (i *nativeIndicator) requestStop(reason string) {
	i.mu.Lock()
	stop := i.stop
	i.mu.Unlock()
	if stop != nil {
		stop(reason)
	}
}
