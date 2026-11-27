package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type uninstallTestAuthority struct {
	seam.BrowserExtensionAuthority
	cancelled bool
	err       error
}

func (a uninstallTestAuthority) RemoveExtension(context.Context, string) (bool, error) {
	return a.cancelled, a.err
}

func TestBrowserExtensionRemoveReply(t *testing.T) {
	const id = "lnoflecboefkeedapbmpechgdhghblmo"
	const reason = "chrome.management.uninstall requires a user gesture."
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	for _, tc := range []struct {
		name      string
		authority uninstallTestAuthority
	}{
		{name: "cancelled", authority: uninstallTestAuthority{cancelled: true}},
		{name: "refused", authority: uninstallTestAuthority{err: seam.TypedError{
			Code: seam.CodeBrowserExtensionRefused, Message: reason, CauseType: seam.RefusalContentRefused,
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			page := &fakePageChannel{}
			r := &Router{ch: page}
			env := Envelope{Kind: KindCommand, SchemaVersion: SchemaBrowserExtensions, CorrelationID: "remove"}
			r.runBrowserExtensions(t.Context(), env, Deps{BrowserExtensions: tc.authority},
				BrowserExtensionsCommand{Action: BrowserExtensionsRemove, ID: id}, log)
			posts := page.snapshot()
			if len(posts) != 1 {
				t.Fatalf("posts = %+v", posts)
			}
			raw, err := json.Marshal(posts[0].payload)
			if err != nil {
				t.Fatal(err)
			}
			var wire struct {
				Payload struct {
					Code      seam.Code
					Message   string
					Cancelled bool
				}
			}
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatal(err)
			}
			if tc.authority.cancelled {
				if !wire.Payload.Cancelled || wire.Payload.Code != "" || strings.Contains(logs.String(), "level=WARN") {
					t.Fatalf("cancel reply = %s, logs = %s", raw, &logs)
				}
				return
			}
			if wire.Payload.Code != seam.CodeBrowserExtensionRefused || wire.Payload.Message != string(seam.CodeBrowserExtensionRefused)+": "+reason ||
				!strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), id) ||
				!strings.Contains(logs.String(), reason) {
				t.Fatalf("refusal reply = %s, logs = %s", raw, &logs)
			}
		})
	}
}
