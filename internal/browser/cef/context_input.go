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
	return h.DoContentContext(ctx, func() error {
		if err := checkNativeInput(ctx, handle); err != nil {
			return err
		}
		C.shim_mouse_move(C.int(handle), C.int(x), C.int(y), C.int(mods))
		h.logOwnerPresentation(handle, "mouse_move")
		return nil
	})
}

// ClickContext is one native input unit: once claimed, focus/down/up finish
// together. Cancellation cannot strand the down event without its release.
func (h *Host) ClickContext(ctx context.Context, handle Handle, x, y, button, count, mods int32) error {
	return h.DoContentContext(ctx, func() error {
		if err := checkNativeInput(ctx, handle); err != nil {
			return err
		}
		// Receipted only when an action named it (click_selector, or the
		// focus click of type_into_selector); key units never are.
		trace := h.beginInputDispatch(ctx, handle, "click", false,
			slog.Int("x", int(x)), slog.Int("y", int(y)), slog.Int("button", int(button)), slog.Int("count", int(count)))
		C.shim_focus(C.int(handle))
		C.shim_mouse_click(C.int(handle), C.int(x), C.int(y), C.int(button), 0, C.int(count), C.int(mods))
		C.shim_mouse_click(C.int(handle), C.int(x), C.int(y), C.int(button), 1, C.int(count), C.int(mods))
		h.endInputDispatch(trace, nil)
		h.logOwnerPresentation(handle, "click")
		return nil
	})
}

func (h *Host) MouseWheelContext(ctx context.Context, handle Handle, x, y, dx, dy int32) error {
	return h.DoContentContext(ctx, func() error {
		if err := checkNativeInput(ctx, handle); err != nil {
			return err
		}
		trace := h.beginInputDispatch(ctx, handle, "wheel", true,
			slog.Int("x", int(x)), slog.Int("y", int(y)), slog.Int("dx", int(dx)), slog.Int("dy", int(dy)))
		err := h.dispatchMouseWheel(handle, x, y, dx, dy, trace)
		h.endInputDispatch(trace, err)
		return err
	})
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
	return h.DoContentContext(ctx, func() error {
		if err := checkNativeInput(ctx, handle); err != nil {
			return err
		}
		for _, e := range sequence {
			C.shim_key_event(C.int(handle), C.int(e.EventType), C.int(e.WindowsKeyCode), C.int(e.NativeKeyCode), C.int(e.Modifiers), C.ushort(e.Character), C.ushort(e.Unmodified))
		}
		return nil
	})
}

func (h *Host) KeyContext(ctx context.Context, handle Handle, eventType, windowsKeyCode, nativeKeyCode, mods int32, char, unmodified uint16) error {
	return h.KeySequenceContext(ctx, handle, []KeyInput{{eventType, windowsKeyCode, nativeKeyCode, mods, char, unmodified}})
}
