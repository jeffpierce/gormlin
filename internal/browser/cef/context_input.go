//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"log/slog"
)

func (h *Host) MouseMoveContext(ctx context.Context, handle Handle, x, y, mods int32) error {
	return h.sendUnobservedInput(ctx, handle, "mouse_move", h.nativeInputDispatch(handle), func() error {
		if C.shim_mouse_move(C.int(handle), C.int(x), C.int(y), C.int(mods)) == 0 {
			return h.refuseInputHost(ctx, handle, "mouse_move", false)
		}
		h.logOwnerPresentation(handle, "mouse_move")
		return nil
	})
}

// ClickContext is one native input unit: once claimed, focus/down/up finish
// together. Cancellation cannot strand the down event without its release.
func (h *Host) ClickContext(ctx context.Context, handle Handle, x, y, button, count, mods int32) error {
	spec := observedInputSpec{unit: "click", kind: observeClick, first: x, second: y, third: button}
	return h.observeInput(ctx, handle, spec, func() error {
		return h.sendClick(ctx, handle, x, y, button, count, mods)
	})
}

func (h *Host) sendClick(ctx context.Context, handle Handle, x, y, button, count, mods int32) error {
	// Emit the native receipt when the action supplies a dispatch ID.
	trace := h.beginInputDispatch(ctx, handle, "click", false,
		slog.Int("x", int(x)), slog.Int("y", int(y)), slog.Int("button", int(button)), slog.Int("count", int(count)))
	var err error
	switch {
	case C.shim_focus(C.int(handle)) == 0:
		err = h.refuseInputHost(ctx, handle, "click_focus", false)
	case C.shim_mouse_click(C.int(handle), C.int(x), C.int(y), C.int(button), 0, C.int(count), C.int(mods)) == 0:
		err = h.refuseInputHost(ctx, handle, "mouse_down", false)
	case C.shim_mouse_click(C.int(handle), C.int(x), C.int(y), C.int(button), 1, C.int(count), C.int(mods)) == 0:
		err = h.refuseInputHost(ctx, handle, "mouse_up", true)
	}
	h.endInputDispatch(trace, err)
	h.logOwnerPresentation(handle, "click")
	return err
}

func (h *Host) MouseWheelContext(ctx context.Context, handle Handle, x, y, dx, dy int32) error {
	return h.sendUnobservedInput(ctx, handle, "wheel", h.nativeInputDispatch(handle), func() error {
		trace := h.beginInputDispatch(ctx, handle, "wheel", true,
			slog.Int("x", int(x)), slog.Int("y", int(y)), slog.Int("dx", int(dx)), slog.Int("dy", int(dy)))
		err := h.dispatchMouseWheel(handle, x, y, dx, dy, trace)
		h.endInputDispatch(trace, err)
		return err
	})
}

func (h *Host) nativeInputDispatch(handle Handle) func(context.Context, func() error) error {
	return func(ctx context.Context, send func() error) error {
		return h.DoContentContext(ctx, func() error {
			if err := checkNativeInput(ctx, handle); err != nil {
				return err
			}
			return send()
		})
	}
}

type KeyInput struct {
	EventType, WindowsKeyCode, NativeKeyCode, Modifiers int32
	Character, Unmodified                               uint16
}

// KeySequenceContext dispatches one coherent stroke or surrogate pair, not a
// whole typing operation. The caller checks cancellation again for each unit.
// Copy before admission so a late native completion never reads caller mutation.
func (h *Host) KeySequenceContext(ctx context.Context, handle Handle, events []KeyInput) error {
	sequence := append([]KeyInput(nil), events...)
	if len(sequence) == 0 {
		return nil
	}
	spec := keyInputObservation(sequence)
	return h.observeInput(ctx, handle, spec, func() error {
		return h.sendKeySequence(ctx, handle, sequence)
	})
}

func keyInputObservation(sequence []KeyInput) observedInputSpec {
	var key int32
	var stroke bool
	var units [2]int32
	var count int
	for _, event := range sequence {
		if event.EventType != KeyChar {
			stroke = true
			if key == 0 {
				key = event.WindowsKeyCode
			}
		} else if count < len(units) {
			units[count] = int32(event.Character)
			count++
		}
	}
	if stroke {
		return observedInputSpec{unit: "key", kind: observeStroke, first: key, second: units[0], third: units[1]}
	}
	return observedInputSpec{unit: "key", kind: observeCharacters, first: units[0], second: units[1]}
}

func (h *Host) sendKeySequence(ctx context.Context, handle Handle, sequence []KeyInput) error {
	for i, e := range sequence {
		if C.shim_key_event(C.int(handle), C.int(e.EventType), C.int(e.WindowsKeyCode), C.int(e.NativeKeyCode), C.int(e.Modifiers), C.ushort(e.Character), C.ushort(e.Unmodified)) == 0 {
			return h.refuseInputHost(ctx, handle, "key", i > 0)
		}
	}
	return nil
}

func (h *Host) KeyContext(ctx context.Context, handle Handle, eventType, windowsKeyCode, nativeKeyCode, mods int32, char, unmodified uint16) error {
	return h.KeySequenceContext(ctx, handle, []KeyInput{{eventType, windowsKeyCode, nativeKeyCode, mods, char, unmodified}})
}
