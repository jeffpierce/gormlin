//go:build linux

package computeruse

import (
	"context"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	atspiCallTimeout = 3 * time.Second
	ifaceAccessible  = "org.a11y.atspi.Accessible"
	ifaceComponent   = "org.a11y.atspi.Component"
	ifaceAction      = "org.a11y.atspi.Action"
	ifaceText        = "org.a11y.atspi.Text"
	ifaceEditable    = "org.a11y.atspi.EditableText"
	ifaceValue       = "org.a11y.atspi.Value"
	ifaceSelection   = "org.a11y.atspi.Selection"
)

// AT-SPI state bit positions (AtspiStateType).
const (
	stChecked       = 4
	stEditable      = 7
	stEnabled       = 8
	stExpandable    = 9
	stExpanded      = 10
	stFocused       = 12
	stIndeterminate = 32
	stSelectable    = 22
	stSelected      = 23
	stShowing       = 25
	stCheckable     = 41
	stReadOnly      = 43
)

type atspiRef struct {
	bus  string
	path dbus.ObjectPath
}

// atspi is one connection to the accessibility bus, reached through the
// session bus. The helper runs in the host's own process tree, not in a
// sandboxed child, so the session bus address is present (see the Linux
// section of docs: sandboxed children have /run/user hidden, roots.go:39).
type atspi struct {
	conn *dbus.Conn
}

func openAtspi() (*atspi, *linuxFail) {
	session, err := dbus.SessionBus()
	if err != nil {
		return nil, fail("linux_atspi_unavailable", "cannot reach the D-Bus session bus (DBUS_SESSION_BUS_ADDRESS): %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), atspiCallTimeout)
	defer cancel()
	var address string
	if err := session.Object("org.a11y.Bus", "/org/a11y/bus").CallWithContext(ctx, "org.a11y.Bus.GetAddress", 0).Store(&address); err != nil {
		return nil, fail("linux_atspi_unavailable", "the session bus has no org.a11y.Bus (is at-spi-bus-launcher running?): %v", err)
	}
	conn, err := dbus.Connect(address)
	if err != nil {
		return nil, fail("linux_atspi_unavailable", "cannot connect to the accessibility bus: %v", err)
	}
	return &atspi{conn: conn}, nil
}

func (a *atspi) close() { _ = a.conn.Close() }

func (a *atspi) call(r atspiRef, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), atspiCallTimeout)
	defer cancel()
	return a.conn.Object(r.bus, r.path).CallWithContext(ctx, method, 0, args...)
}

func (a *atspi) prop(r atspiRef, iface, name string) (dbus.Variant, error) {
	var v dbus.Variant
	err := a.call(r, "org.freedesktop.DBus.Properties.Get", iface, name).Store(&v)
	return v, err
}

func (a *atspi) children(r atspiRef) ([]atspiRef, error) {
	var kids []struct {
		Bus  string
		Path dbus.ObjectPath
	}
	if err := a.call(r, ifaceAccessible+".GetChildren").Store(&kids); err != nil {
		return nil, err
	}
	out := make([]atspiRef, len(kids))
	for i, k := range kids {
		out[i] = atspiRef{k.Bus, k.Path}
	}
	return out, nil
}

func (a *atspi) name(r atspiRef) string {
	if v, err := a.prop(r, ifaceAccessible, "Name"); err == nil {
		s, _ := v.Value().(string)
		return s
	}
	return ""
}

func (a *atspi) description(r atspiRef) string {
	if v, err := a.prop(r, ifaceAccessible, "Description"); err == nil {
		s, _ := v.Value().(string)
		return s
	}
	return ""
}

func (a *atspi) roleName(r atspiRef) string {
	var s string
	if err := a.call(r, ifaceAccessible+".GetRoleName").Store(&s); err != nil {
		return "unknown"
	}
	return strings.ReplaceAll(s, " ", "_")
}

func (a *atspi) states(r atspiRef) (uint64, error) {
	var sets []uint32
	if err := a.call(r, ifaceAccessible+".GetState").Store(&sets); err != nil {
		return 0, err
	}
	var bits uint64
	for i, w := range sets {
		if i < 2 {
			bits |= uint64(w) << (32 * i)
		}
	}
	return bits, nil
}

func hasState(bits uint64, s uint) bool { return bits&(1<<s) != 0 }

func (a *atspi) interfaces(r atspiRef) map[string]bool {
	var list []string
	out := map[string]bool{}
	if err := a.call(r, ifaceAccessible+".GetInterfaces").Store(&list); err == nil {
		for _, i := range list {
			out[i] = true
		}
	}
	return out
}

// extents returns screen-coordinate bounds; a node without Component has none.
func (a *atspi) extents(r atspiRef) (Rect, bool) {
	var e struct{ X, Y, W, H int32 }
	if err := a.call(r, ifaceComponent+".GetExtents", uint32(0)).Store(&e); err != nil {
		linuxTrace("extents of %s unreadable: %v", elementID(r), err)
		return Rect{}, false
	}
	return Rect{int(e.X), int(e.Y), int(e.W), int(e.H)}, true
}

func (a *atspi) text(r atspiRef, limit int) (string, bool) {
	// Recheck at the read boundary, including focused/explicit text requests.
	role := a.roleName(r)
	if role == "" || role == "password_text" {
		return "", false
	}
	v, err := a.prop(r, ifaceText, "CharacterCount")
	if err != nil {
		return "", false
	}
	count, _ := v.Value().(int32)
	end := int(count)
	truncated := end > limit
	if truncated {
		end = limit
	}
	var s string
	if err := a.call(r, ifaceText+".GetText", int32(0), int32(end)).Store(&s); err != nil {
		return "", false
	}
	return s, truncated
}

func (a *atspi) actions(r atspiRef) []string {
	var n int32
	if v, err := a.prop(r, ifaceAction, "NActions"); err == nil {
		n, _ = v.Value().(int32)
	}
	out := make([]string, 0, n)
	for i := int32(0); i < n; i++ {
		var name string
		if err := a.call(r, ifaceAction+".GetName", i).Store(&name); err == nil {
			out = append(out, name)
		}
	}
	return out
}

func dbusTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), atspiCallTimeout)
}
