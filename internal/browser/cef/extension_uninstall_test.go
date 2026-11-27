//go:build windows || darwin || linux

package cef

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const uninstallTestID = "lnoflecboefkeedapbmpechgdhghblmo"

func TestExtensionUninstallRequestUsesGesture(t *testing.T) {
	raw, err := extUninstallRequest(17, uninstallTestID)
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		ID     int
		Method string
		Params extUninstallParams
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatal(err)
	}
	p := request.Params
	if request.ID != 17 || request.Method != "Runtime.evaluate" ||
		!p.UserGesture || !p.AwaitPromise || !p.ReturnByValue ||
		!strings.Contains(p.Expression, fmt.Sprintf("chrome.management.uninstall(%q, {showConfirmDialog: true}", uninstallTestID)) {
		t.Fatalf("uninstall request = %s", raw)
	}
}

func TestExtensionUninstallOutcome(t *testing.T) {
	const refused = "chrome.management.uninstall requires a user gesture."
	for _, tc := range []struct {
		name, message string
		cancelled     bool
	}{
		{name: "confirmed"},
		{name: "cancelled", message: "Extension " + uninstallTestID + " uninstall canceled by user.", cancelled: true},
		{name: "refused", message: refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := extUninstallReply{true, fmt.Sprintf(`{"result":{"value":{"error":%q}}}`, tc.message)}
			cancelled, err := extUninstallOutcome(uninstallTestID, reply)
			if cancelled != tc.cancelled {
				t.Fatalf("cancelled = %v, err = %v", cancelled, err)
			}
			if tc.message == refused {
				var typed seam.TypedError
				if !errors.As(err, &typed) || typed.Code != seam.CodeBrowserExtensionRefused || typed.Message != refused {
					t.Fatalf("refusal = %#v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestExtensionUninstallDevToolsRefusal(t *testing.T) {
	const message = "Cannot find default execution context"
	cancelled, err := extUninstallOutcome(uninstallTestID, extUninstallReply{
		payload: fmt.Sprintf(`{"code":-32000,"message":%q}`, message),
	})
	var typed seam.TypedError
	if cancelled || !errors.As(err, &typed) || typed.Code != seam.CodeBrowserExtensionRefused || typed.Message != message {
		t.Fatalf("cancelled = %v, refusal = %#v", cancelled, err)
	}
}
