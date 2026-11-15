//go:build linux

package computeruse

import (
	"encoding/binary"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// x11 is one connection to the display for the duration of one helper request.
type x11 struct {
	c          *xgb.Conn
	root       xproto.Window
	atoms      map[string]xproto.Atom
	recoveryID string
	recovery   *inputRecovery
	recovering bool
}

func openX11() (*x11, *linuxFail) {
	if f := checkLinuxSession(); f != nil {
		return nil, f
	}
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fail("linux_x11_connect_failed", "cannot connect to the X11 display: %v", err)
	}
	setup := xproto.Setup(c)
	return &x11{c: c, root: setup.DefaultScreen(c).Root, atoms: map[string]xproto.Atom{}}, nil
}

func (x *x11) close() { x.c.Close() }

func (x *x11) atom(name string) (xproto.Atom, *linuxFail) {
	if a, ok := x.atoms[name]; ok {
		return a, nil
	}
	reply, err := xproto.InternAtom(x.c, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, fail("x11_atom_failed", "interning atom %s: %v", name, err)
	}
	x.atoms[name] = reply.Atom
	return reply.Atom, nil
}

// prop reads a property; a missing property is (nil, nil), a protocol error is typed.
func (x *x11) prop(w xproto.Window, name string) (*xproto.GetPropertyReply, *linuxFail) {
	a, f := x.atom(name)
	if f != nil {
		return nil, f
	}
	reply, err := xproto.GetProperty(x.c, false, w, a, xproto.GetPropertyTypeAny, 0, 4096).Reply()
	if err != nil {
		return nil, fail("x11_property_failed", "reading %s on window %d: %v", name, w, err)
	}
	if reply.Format == 0 {
		return nil, nil
	}
	return reply, nil
}

func (x *x11) longs(w xproto.Window, name string) ([]uint32, *linuxFail) {
	reply, f := x.prop(w, name)
	if f != nil || reply == nil || reply.Format != 32 {
		return nil, f
	}
	out := make([]uint32, len(reply.Value)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(reply.Value[i*4:])
	}
	return out, nil
}

func (x *x11) text(w xproto.Window, name string) (string, *linuxFail) {
	reply, f := x.prop(w, name)
	if f != nil || reply == nil {
		return "", f
	}
	return strings.TrimRight(string(reply.Value), "\x00"), nil
}

// rootMessage sends a 32-bit-format client message to the root window with the
// substructure masks every EWMH window manager listens on.
func (x *x11) rootMessage(w xproto.Window, name string, data ...uint32) *linuxFail {
	t, f := x.atom(name)
	if f != nil {
		return f
	}
	d := make([]uint32, 5)
	copy(d, data)
	ev := xproto.ClientMessageEvent{Format: 32, Window: w, Type: t, Data: xproto.ClientMessageDataUnionData32New(d)}
	err := xproto.SendEventChecked(x.c, false, x.root, xproto.EventMaskSubstructureNotify|xproto.EventMaskSubstructureRedirect, string(ev.Bytes())).Check()
	if err != nil {
		return fail("x11_send_event_failed", "sending %s: %v", name, err)
	}
	return nil
}

// requireEWMH refuses a display whose window manager does not announce EWMH:
// window lists, states, activation and move/resize all depend on it.
func (x *x11) requireEWMH() *linuxFail {
	check, f := x.longs(x.root, "_NET_SUPPORTING_WM_CHECK")
	if f != nil {
		return f
	}
	if len(check) == 0 {
		return fail("linux_ewmh_unavailable", "no EWMH window manager is running on this display (_NET_SUPPORTING_WM_CHECK is absent); window list and window controls need one")
	}
	return nil
}

func (x *x11) sync() *linuxFail {
	if _, err := xproto.GetInputFocus(x.c).Reply(); err != nil {
		return fail("x11_sync_failed", "display round trip failed: %v", err)
	}
	return nil
}
