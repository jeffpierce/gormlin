//go:build ceftrustedinput && linux

package cef

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func init() { verifyProbeText = verifyLinuxProbeText }

// verifyLinuxProbeText types through the product's text path, one character at
// a time as type_into_selector does, and compares what each field then holds.
func verifyLinuxProbeText(t *testing.T, ctx context.Context, host *Host, handle Handle) {
	t.Helper()
	ctx = diag.WithDispatch(ctx, diag.Dispatch{ID: "linux-text-probe", Action: "trusted_input_probe"})
	var ascii strings.Builder
	for c := ' '; c <= '~'; c++ {
		ascii.WriteRune(c)
	}
	for _, field := range []struct {
		id, text string
		y        int32
	}{
		{"i", "aQz1 !~é Привет 日本語 😀", 100},
		{"i", ascii.String(), 100},
		{"ta", "tab\tnew\nline", 370},
	} {
		before := readProbe(t, ctx, host, handle, "document.getElementById('"+field.id+"').value")
		if err := host.ClickContext(ctx, handle, 100, field.y, 0, 1, 0); err != nil {
			t.Errorf("click %s: %v", field.id, err)
			continue
		}
		_ = readProbe(t, ctx, host, handle, "(() => { const f = document.getElementById('"+field.id+"'); f.selectionStart = f.value.length; window.probeKeys = []; return ''; })()")
		for _, r := range strings.ReplaceAll(field.text, "\n", "\r") { // as the browser tool sends a line break
			if err := host.TextKeyContext(ctx, handle, r, false); err != nil {
				t.Errorf("type %q: %v", r, err)
			}
			drainProbeEvents(host)
		}
		time.Sleep(200 * time.Millisecond)
		got := strings.TrimPrefix(readProbe(t, ctx, host, handle, "document.getElementById('"+field.id+"').value"), before)
		if got != field.text {
			t.Errorf("field %s holds %q, typed %q", field.id, got, field.text)
		} else {
			t.Logf("field %s holds what was typed: %q", field.id, got)
		}
		checkProbeKeys(t, readProbe(t, ctx, host, handle, "JSON.stringify(window.probeKeys)"), field.text)
	}

	if err := host.TextKeyContext(ctx, handle, 0, true); err != nil {
		t.Errorf("Enter: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := readProbe(t, ctx, host, handle, "document.getElementById('ta').value"); !strings.HasSuffix(got, "line\n") {
		t.Errorf("Enter in the textarea left %q", got)
	}
	err := host.TextKeyContext(ctx, handle, '\x01', false)
	if refused, ok := err.(*inputDeliveryError); !ok || refused.cause != "control_character_has_no_text" {
		t.Errorf("a control character must be refused with its cause, got %v", err)
	}
	verifyLinuxDroppedCharacter(t, ctx, host, handle)
	verifyLinuxLineBreaks(t, ctx, host, handle)
}

// checkProbeKeys requires trusted events, a keypress and an input for every
// character, and a key down and up with that key's code for every ASCII one.
func checkProbeKeys(t *testing.T, raw, text string) {
	t.Helper()
	var events []struct {
		Type, Key, Code string
		Trusted         bool
	}
	if err := json.Unmarshal([]byte(raw), &events); err != nil {
		t.Fatalf("probe keys %q: %v", raw, err)
	}
	seen := map[string][]string{}
	for _, e := range events {
		if !e.Trusted {
			t.Errorf("%s %q arrived with isTrusted=false", e.Type, e.Key)
		}
		if e.Type != "input" && e.Key == "" || (e.Type == "keydown" || e.Type == "keyup") && e.Code == "" {
			t.Errorf("%s has key %q and code %q", e.Type, e.Key, e.Code)
		}
		seen[e.Type] = append(seen[e.Type], e.Key)
	}
	typed, keyed := []rune(text), []rune{}
	for _, r := range typed {
		if r >= ' ' && r <= '~' {
			keyed = append(keyed, r)
		}
	}
	if len(seen["keypress"]) != len(typed) || len(seen["input"]) != len(typed) {
		t.Errorf("%d characters gave %d keypress and %d input events", len(typed), len(seen["keypress"]), len(seen["input"]))
	}
	for _, name := range []string{"keydown", "keyup"} {
		if got := strings.Join(seen[name], ""); got != string(keyed) {
			t.Errorf("%s keys = %q, want %q", name, got, string(keyed))
		}
	}
}

func readProbe(t *testing.T, ctx context.Context, host *Host, handle Handle, expression string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	read, err := host.ReadContextEval(ctx, handle, nil, expression)
	if err != nil {
		t.Fatalf("read probe page: %v", err)
	}
	return read.Value
}

func drainProbeEvents(host *Host) {
	for {
		select {
		case <-host.Events():
		default:
			return
		}
	}
}
