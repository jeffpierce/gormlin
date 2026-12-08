//go:build windows || darwin || linux

package cef

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestPrivateDownloadRefusalHasNoticeNotDownloadRow(t *testing.T) {
	var logs bytes.Buffer
	host := &Host{events: make(chan Event, 1), log: slog.New(slog.NewTextHandler(&logs, nil))}
	setActiveHost(host)
	t.Cleanup(func() { clearActiveHost(host) })

	notifyPrivateDownloadRefusal(0, "before_download") // native popup has no adopted tab yet
	select {
	case got := <-host.events:
		if got.Kind != EventDownloadRefused || got.Handle != 0 ||
			got.Download.Failure != "Downloads are off in Private tabs." ||
			got.Download.Name != "" || got.Download.Path != "" || got.Download.State != "" {
			t.Fatalf("expected plain mode notice rather than a download row: %+v", got)
		}
	default:
		t.Fatal("pending Private download refusal was not sent to browser chrome")
	}
	for _, part := range []string{"browser.download.refused", "code=ERR-BROWSER-PRIVATE-DOWNLOAD",
		"cause=private_tab", "stage=before_download"} {
		if !strings.Contains(logs.String(), part) {
			t.Errorf("missing %q in log: %s", part, logs.String())
		}
	}
}
