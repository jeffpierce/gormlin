//go:build ceftrustedinput && linux

package cef

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// verifyLinuxDroppedCharacter leaves the character event out of a stroke: the
// page gets the key down and up and no text, so nothing may be confirmed.
func verifyLinuxDroppedCharacter(t *testing.T, ctx context.Context, host *Host, handle Handle) {
	t.Helper()
	_ = readProbe(t, ctx, host, handle, "(() => { window.probeKeys = []; return ''; })()")
	stroke := textKeyFor('a')
	stroke.events = []int32{KeyRawKeyDown, KeyUp}
	err := host.sendTextKey(ctx, handle, stroke)
	keys := readProbe(t, ctx, host, handle, "window.probeKeys.map(k => k.type).join(' ')")
	drainProbeEvents(host)
	if keys != "keydown keyup" {
		t.Errorf("a stroke without its character gave the page %q", keys)
	}
	var delivery *inputDeliveryError
	if !errors.As(err, &delivery) || !delivery.InputDeliveryUnconfirmed() {
		t.Errorf("a stroke whose character was dropped must be unconfirmed, got %v", err)
	} else {
		t.Logf("a stroke whose character was dropped: %v", err)
	}
}

// verifyLinuxLineBreaks types through the browser tool itself, which decides
// what a line break in the text means for the element it goes to.
func verifyLinuxLineBreaks(t *testing.T, ctx context.Context, host *Host, handle Handle) {
	t.Helper()
	family := &browsertools.Family{Host: probeToolHost{host: host, handle: handle}, DOM: probeToolDOM{host: host, handle: handle},
		AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }}
	for _, c := range []struct {
		name, selector, text, read, want string
		refused                          bool
	}{
		{"one-line field in a form", "#one", "abc\ndef", "JSON.stringify([one.value, window.probeSubmits])", `["",0]`, true},
		{"label of that field", "#lb", "abc\r\ndef", "JSON.stringify([one.value, window.probeSubmits])", `["",0]`, true},
		{"one-line field in a shadow root", "#sh", "abc\ndef", "JSON.stringify(sh.shadowRoot.firstChild.value)", `""`, true},
		{"one-line field, no break", "#one", "abc def", "JSON.stringify([one.value, window.probeSubmits])", `["abc def",0]`, false},
		{"textarea", "#ta", "a\r\nb\nc", "JSON.stringify(ta.value)", `"a\nb\nc"`, false},
		{"textarea, CR alone", "#ta", "a\rb", "JSON.stringify(ta.value)", `"a\nb"`, false},
		{"contenteditable", "#ed", "a\r\nb\nc", "JSON.stringify(ed.innerText)", `"a\nb\nc"`, false},
	} {
		_ = readProbe(t, ctx, host, handle, "(() => { one.value = ta.value = ed.textContent = ''; window.probeSubmits = 0; return ''; })()")
		args, _ := json.Marshal(map[string]any{"action": "type_into_selector", "selector": c.selector, "text": c.text, "submit": false})
		_, err := family.Dispatch(ctx, tools.ToolCall{ID: "line-break-probe", Arguments: args})
		drainProbeEvents(host)
		got := readProbe(t, ctx, host, handle, c.read)
		if got != c.want {
			t.Errorf("%s: %q left %s, want %s", c.name, c.text, got, c.want)
		}
		var refusal *browsertools.Error
		refused := errors.As(err, &refusal) && refusal.Code == "ERR-BROWSER-INPUT-LINE-BREAK" && !refusal.EffectUncertain()
		if refused != c.refused || !refused && err != nil {
			t.Errorf("%s: %q: want refused=%t, got error %v", c.name, c.text, c.refused, err)
		}
		t.Logf("%s: %q left %s, error %v", c.name, c.text, got, err)
	}
}

type probeToolHost struct {
	browsertools.BrowserHost
	host   *Host
	handle Handle
}

func (probeToolHost) ConfirmsInputDelivery() bool                       { return true }
func (probeToolHost) MouseMove(context.Context, float64, float64) error { return nil }
func (p probeToolHost) MouseClick(ctx context.Context, x, y float64) error {
	return p.host.ClickContext(ctx, p.handle, int32(x), int32(y), 0, 1, 0)
}
func (p probeToolHost) Key(ctx context.Context, ev browsertools.KeyEvent) error {
	defer drainProbeEvents(p.host)
	return p.host.TextKeyContext(ctx, p.handle, ev.Character, ev.IsEnter)
}

type probeToolDOM struct {
	browsertools.DOM
	host   *Host
	handle Handle
}

func (p probeToolDOM) ResolveTarget(ctx context.Context, selector string) (browsertools.Target, error) {
	target, err := dom.NativeResolveTarget(ctx, func(ctx context.Context, expected *seam.BrowserReadContext, script string) (string, seam.BrowserReadContext, error) {
		read, err := p.host.ReadContextEval(ctx, p.handle, expected, script)
		return read.Value, read.Context, err
	}, selector)
	r := target.Rect
	return browsertools.Target{Rect: browsertools.Rect{X: float64(r.X), Y: float64(r.Y), Width: float64(r.Width), Height: float64(r.Height)},
		Hazard: target.Hazard, Reason: target.Reason, SingleLine: target.SingleLine, Context: target.Context, ObservedAt: target.ObservedAt}, err
}
