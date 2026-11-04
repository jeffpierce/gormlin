package cef

import "testing"

func TestConsoleLogAttrsNeverCarryPageText(t *testing.T) {
	attrs := consoleLogAttrs(ConsoleMessage{Source: "gormlin://shell/assets/app.js?v=1", Line: 7, Message: "Secret token abc"})
	if attrs[1] != "gormlin://shell/assets/app.js" || attrs[5] != "" {
		t.Fatalf("attrs = %v, want source without query and no tag for free text", attrs)
	}
	attrs = consoleLogAttrs(ConsoleMessage{Message: "bridge.client.unparsed {reason}"})
	if attrs[5] != "bridge.client.unparsed" {
		t.Fatalf("tag = %v, want our own event name", attrs[5])
	}
}
