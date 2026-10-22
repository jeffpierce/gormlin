//go:build windows

package alerts

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// toastScriptDumpEnv lets a diagnosis run capture the exact script the product
// would hand PowerShell, so the document can be validated against the real
// WinRT parser without showing a notification.
const toastScriptDumpEnv = "GORMLIN_TOAST_SCRIPT_OUT"

func TestToastScriptEmbedsWellFormedIdentity(t *testing.T) {
	notice := ToastNotice{Title: "Gormlin needs a ruling", Body: "A task is parked on a hold.", Event: holdEvent()}
	script := buildToastScript(notice)
	if path := os.Getenv(toastScriptDumpEnv); path != "" {
		if err := os.WriteFile(filepath.Clean(path), []byte(script), 0o600); err != nil {
			t.Fatalf("dump script: %v", err)
		}
		t.Logf("toast script written to %s", path)
	}
	document := toastDocument(t, script)
	if err := xml.Unmarshal([]byte(document), new(struct{})); err != nil {
		t.Fatalf("toast document is not well-formed XML: %v\n%s", err, document)
	}
	if strings.Contains(document, "'") {
		t.Fatal("a raw apostrophe would terminate the PowerShell literal holding the document")
	}
	for _, want := range []string{`launch="` + ToastActivationScheme + "://", "hold_generation=1", "hold_id=hold-7f3a"} {
		if !strings.Contains(document, want) {
			t.Fatalf("toast document is missing %q:\n%s", want, document)
		}
	}
	if !strings.Contains(script, "$toast.Tag = '"+ToastTag(notice.Event.ID)+"'") {
		t.Fatal("script does not set the event's notification tag")
	}
	if !strings.Contains(script, "$toast.Group = '"+ToastGroup+"'") {
		t.Fatal("script does not set the notification group")
	}
	// The action exists only because the receiver does: the registered protocol,
	// the single-instance forward, and the host route that resolves the exact
	// event. Its arguments must be the same activation URI as `launch`, or the
	// button and the body would open two different things.
	if !strings.Contains(document, `<action content="`+ToastActionContent+`" activationType="protocol" arguments="`+xmlEscape(ToastLaunchArgument(notice.Event))+`"/>`) {
		t.Fatalf("toast document has no protocol action carrying this event's activation URI:\n%s", document)
	}
	if !strings.Contains(document, `activationType="protocol" launch="`+xmlEscape(ToastLaunchArgument(notice.Event))+`"`) {
		t.Fatalf("the toast body does not activate the registered protocol:\n%s", document)
	}
}

func toastDocument(t *testing.T, script string) string {
	t.Helper()
	const open = "$xml.LoadXml('"
	start := strings.Index(script, open)
	if start < 0 {
		t.Fatal("script does not load a toast document")
	}
	rest := script[start+len(open):]
	end := strings.Index(rest, "')")
	if end < 0 {
		t.Fatal("toast document literal is unterminated")
	}
	return rest[:end]
}
