package cef

import (
	"reflect"
	"testing"
)

func TestConsoleLogAttrsUseOnlyHostAuthoredMetadata(t *testing.T) {
	attrs := consoleLogAttrs(ConsoleMessage{
		Source:  "https://user:secret@example.test/private?token=sentinel",
		Line:    7,
		Message: "bridge.client.unparsed secret-sentinel",
	})
	want := []any{"event_code", "cef.page_console", "host_log_level", "info", "event_count", 1}
	if !reflect.DeepEqual(attrs, want) {
		t.Fatalf("attrs = %v, want fixed host metadata %v", attrs, want)
	}
}
