//go:build linux

package nativeui

import (
	"context"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// CEF currently exposes an X11/XWayland XID, not a Wayland exported handle.
// Verify that it remains a live window of this process before parenting a modal.
func validatePortalOwner(ctx context.Context, owner uintptr, ownerPID uint32) error {
	conn, err := xgb.NewConn()
	if err != nil {
		return err
	}
	defer conn.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()
	atom, err := xproto.InternAtom(conn, true, uint16(len("_NET_WM_PID")), "_NET_WM_PID").Reply()
	if err != nil {
		return err
	}
	if atom == nil || atom.Atom == 0 {
		return ErrInvalidOwner
	}
	property, err := xproto.GetProperty(conn, false, xproto.Window(owner), atom.Atom, xproto.AtomCardinal, 0, 1).Reply()
	if err != nil {
		return err
	}
	if property == nil || property.Type != xproto.AtomCardinal || property.Format != 32 || property.ValueLen != 1 || len(property.Value) != 4 || xgb.Get32(property.Value) != ownerPID {
		return ErrInvalidOwner
	}
	_, err = xproto.GetWindowAttributes(conn, xproto.Window(owner)).Reply()
	return err
}
