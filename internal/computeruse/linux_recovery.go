//go:build linux

package computeruse

import (
	"encoding/json"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
	"slices"
)

const recoveryProp = "GORMLIN_CU_INPUT_RECOVERY"

type inputRecovery struct {
	ID       string
	Keys     []byte
	Code     byte
	Original []xproto.Keysym
	Bound    []xproto.Keysym
}

func (x *x11) readRecovery() (*inputRecovery, *linuxFail) {
	p, f := x.prop(x.root, recoveryProp)
	if f != nil || p == nil {
		return nil, f
	}
	var r inputRecovery
	if p.Format != 8 || p.BytesAfter != 0 || json.Unmarshal(p.Value, &r) != nil || r.ID == "" || len(r.Keys) > 256 || len(r.Original) > 255 || len(r.Original) != len(r.Bound) {
		return nil, fail("input_recovery_invalid", "pending X11 input recovery record is invalid")
	}
	return &r, nil
}
func (x *x11) beginRecovery() *linuxFail {
	if x.recoveryID == "" {
		return fail("input_recovery_missing", "host recovery identity is required for text input")
	}
	if err := xproto.GrabServerChecked(x.c).Check(); err != nil {
		return fail("input_recovery_unavailable", "cannot serialize recovery admission: %v", err)
	}
	defer xproto.UngrabServer(x.c)
	r, f := x.readRecovery()
	if f != nil {
		return f
	}
	if r != nil {
		return fail("input_recovery_pending", "earlier native input cleanup must finish before new text input")
	}
	x.recovery = &inputRecovery{ID: x.recoveryID}
	return x.saveRecovery()
}
func (x *x11) saveRecovery() *linuxFail {
	data, err := json.Marshal(x.recovery)
	if err != nil {
		return fail("input_recovery_invalid", "encoding recovery journal: %v", err)
	}
	a, f := x.atom(recoveryProp)
	if f != nil {
		return f
	}
	if err = xproto.ChangePropertyChecked(x.c, xproto.PropModeReplace, x.root, a, xproto.AtomString, 8, uint32(len(data)), data).Check(); err != nil {
		return failEffect("input_recovery_unavailable", "saving input recovery: %v", err)
	}
	return nil
}
func (x *x11) clearRecovery() *linuxFail {
	a, f := x.atom(recoveryProp)
	if f != nil {
		return f
	}
	if err := xproto.DeletePropertyChecked(x.c, x.root, a).Check(); err != nil {
		return failEffect("input_cleanup_unconfirmed", "clearing input recovery: %v", err)
	}
	x.recovery = nil
	return nil
}
func (x *x11) recoverInput() *linuxFail {
	if x.recoveryID == "" {
		return failEffect("input_cleanup_identity_missing", "host input recovery identity is missing")
	}
	r, f := x.readRecovery()
	if f != nil {
		return f
	}
	if r == nil {
		return nil
	} // Worker was killed before its first possible effect.
	if x.recoveryID == "" || r.ID != x.recoveryID {
		return failEffect("input_cleanup_identity_mismatch", "pending input belongs to another request; recovery retained")
	}
	x.recovering = true
	defer func() { x.recovering = false }()
	for _, k := range r.Keys {
		if f = x.fake(evKeyRelease, k, 0, 0); f != nil {
			return f
		}
	}
	if len(r.Original) > 0 {
		current, err := xproto.GetKeyboardMapping(x.c, xproto.Keycode(r.Code), 1).Reply()
		if err != nil {
			return failEffect("input_cleanup_unconfirmed", "reading scratch mapping: %v", err)
		}
		if !slices.Equal(current.Keysyms, r.Original) {
			if !slices.Equal(current.Keysyms, r.Bound) {
				return failEffect("input_cleanup_mapping_changed", "scratch mapping changed independently; original recovery retained")
			}
			if err = xproto.ChangeKeyboardMappingChecked(x.c, 1, xproto.Keycode(r.Code), byte(len(r.Original)), r.Original).Check(); err != nil {
				return failEffect("input_cleanup_unconfirmed", "restoring scratch mapping: %v", err)
			}
		}
	}
	if f = x.sync(); f != nil {
		return f
	}
	return x.clearRecovery()
}

func (x *x11) fake(kind, detail byte, px, py int) *linuxFail {
	if x.recovery != nil && !x.recovering && kind == evKeyPress {
		if !slices.Contains(x.recovery.Keys, detail) {
			x.recovery.Keys = append(x.recovery.Keys, detail)
		}
		if f := x.saveRecovery(); f != nil {
			return f
		}
	}
	if err := xtest.FakeInputChecked(x.c, kind, detail, 0, x.root, int16(px), int16(py), 0).Check(); err != nil {
		return fail("x11_input_failed", "XTest fake input type %d detail %d: %v", kind, detail, err)
	}
	if x.recovery != nil && !x.recovering && kind == evKeyRelease {
		x.recovery.Keys = slices.DeleteFunc(x.recovery.Keys, func(k byte) bool { return k == detail })
		if f := x.saveRecovery(); f != nil {
			return f
		}
	}
	return nil
}
