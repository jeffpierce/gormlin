//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestProbeKeyExpectationMatchesPlatformInput(t *testing.T) {
	for _, tc := range []struct {
		goos string
		want []string
	}{
		{"windows", []string{"keydown", "keypress", "keyup"}},
		{"linux", []string{"keydown", "keypress", "input", "keyup"}},
	} {
		want, err := probeKeyExpectationFor(tc.goos)
		if err != nil || !reflect.DeepEqual(want.eventTypes, tc.want) {
			t.Fatalf("%s requirements = %v, %v; want %v", tc.goos, want.eventTypes, err, tc.want)
		}
	}
	if _, err := probeKeyExpectationFor("unsupported"); err == nil {
		t.Fatal("unsupported platform silently selected an expectation")
	}
}

func TestProbeLinuxRequiresTrustedCharacterAndText(t *testing.T) {
	want, _ := probeKeyExpectationFor("linux")
	for _, tc := range []struct {
		name   string
		change func(map[string]probeEvent)
		cause  string
	}{
		{"key, character and text", func(map[string]probeEvent) {}, ""},
		{"missing keypress", func(got map[string]probeEvent) { delete(got, "keypress") }, "never reported keypress"},
		{"missing keydown", func(got map[string]probeEvent) { delete(got, "keydown") }, "never reported keydown"},
		{"missing input", func(got map[string]probeEvent) { delete(got, "input") }, "never reported input"},
		{"untrusted keypress", func(got map[string]probeEvent) { e := got["keypress"]; e.Trusted = false; got["keypress"] = e }, "isTrusted=false"},
		{"untrusted input", func(got map[string]probeEvent) { e := got["input"]; e.Trusted = false; got["input"] = e }, "isTrusted=false"},
		{"wrong key", func(got map[string]probeEvent) { e := got["keypress"]; e.Key = "b"; got["keypress"] = e }, "keypress key"},
		{"wrong character", func(got map[string]probeEvent) { e := got["keypress"]; e.CharCode = 'b'; got["keypress"] = e }, "keypress charCode"},
		{"wrong data", func(got map[string]probeEvent) { e := got["input"]; e.Data = "b"; got["input"] = e }, "input data"},
		{"wrong value", func(got map[string]probeEvent) { e := got["input"]; e.Value = "ab"; got["input"] = e }, "input data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string]probeEvent{}
			for _, raw := range []string{
				`{"type":"keydown","trusted":true,"key":"a"}`,
				`{"type":"keyup","trusted":true,"key":"a"}`,
				`{"type":"keypress","trusted":true,"key":"a","char_code":97}`,
				`{"type":"input","trusted":true,"data":"a","value":"a"}`,
			} {
				var event probeEvent
				if err := json.Unmarshal([]byte(raw), &event); err != nil {
					t.Fatal(err)
				}
				got[event.Type] = event
			}
			tc.change(got)
			problems := strings.Join(want.problems(got), "; ")
			if tc.cause == "" && problems != "" || tc.cause != "" && !strings.Contains(problems, tc.cause) {
				t.Fatalf("problems = %q, want cause %q", problems, tc.cause)
			}
		})
	}
}

func TestProbeWindowsKeepsPhysicalKeyRequirements(t *testing.T) {
	want, _ := probeKeyExpectationFor("windows")
	got := map[string]probeEvent{
		"keydown":  {Type: "keydown", Trusted: true, Key: "a"},
		"keypress": {Type: "keypress", Trusted: true, Key: "a"},
		"keyup":    {Type: "keyup", Trusted: true, Key: "a"},
	}
	if problems := want.problems(got); len(problems) != 0 {
		t.Fatal(problems)
	}
	delete(got, "keyup")
	if problems := strings.Join(want.problems(got), "; "); !strings.Contains(problems, "never reported keyup") {
		t.Fatalf("physical release requirement lost: %s", problems)
	}
	got["keydown"] = probeEvent{Type: "keydown", Trusted: true, Key: "b"}
	if problems := strings.Join(want.problems(got), "; "); !strings.Contains(problems, "keydown key") {
		t.Fatalf("physical key identity requirement lost: %s", problems)
	}
}
