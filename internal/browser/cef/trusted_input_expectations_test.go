//go:build ceftrustedinput && (windows || linux)

package cef

import "fmt"

type probeEvent struct {
	Type     string  `json:"type"`
	Trusted  bool    `json:"trusted"`
	Key      string  `json:"key"`
	CharCode int     `json:"char_code"`
	Data     string  `json:"data"`
	Value    string  `json:"value"`
	ClientX  float64 `json:"client_x"`
	ClientY  float64 `json:"client_y"`
}

type probeKeyExpectation struct {
	eventTypes []string
	keyEvent   string
	text       string
}

func probeKeyExpectationFor(goos string) (probeKeyExpectation, error) {
	switch goos {
	case "windows":
		return probeKeyExpectation{
			eventTypes: []string{"keydown", "keypress", "keyup"}, keyEvent: "keydown",
		}, nil
	case "linux":
		// TextKeyContext's non-Enter path sends KEYEVENT_CHAR only. CEF
		// g8ea0c73 and Chromium 156.0.8078.88 map it to keypress, without
		// synthesizing keydown/keyup. Observe the resulting text as well.
		return probeKeyExpectation{
			eventTypes: []string{"keypress", "input"}, keyEvent: "keypress", text: "a",
		}, nil
	default:
		return probeKeyExpectation{}, fmt.Errorf("no trusted-input probe expectation for %s", goos)
	}
}

// problems is independent of CEF so its observation contract can be checked
// without bootstrapping an engine. Its success is not a native-input receipt.
func (want probeKeyExpectation) problems(got map[string]probeEvent) []string {
	var problems []string
	for _, name := range want.eventTypes {
		if _, ok := got[name]; !ok {
			problems = append(problems, "page never reported "+name)
		}
	}
	for name, event := range got {
		if !event.Trusted {
			problems = append(problems, name+" arrived with isTrusted=false")
		}
	}
	if event, ok := got[want.keyEvent]; ok && event.Key != "a" {
		problems = append(problems, fmt.Sprintf("%s key = %q, want %q", want.keyEvent, event.Key, "a"))
	}
	if want.text != "" {
		if event, ok := got["keypress"]; ok && event.CharCode != int('a') {
			problems = append(problems, fmt.Sprintf("keypress charCode = %d, want %d", event.CharCode, 'a'))
		}
		if event, ok := got["input"]; ok && (event.Data != want.text || event.Value != want.text) {
			problems = append(problems, fmt.Sprintf("input data = %q, value = %q, want %q", event.Data, event.Value, want.text))
		}
	}
	return problems
}
