//go:build windows || darwin || linux

package cef

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const uninstallTestID = "lnoflecboefkeedapbmpechgdhghblmo"

func TestExtensionUninstallGeometryReadOnlyFindsChromeRemoveControl(t *testing.T) {
	script, err := extUninstallGeometryScript(uninstallTestID)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{`extensions-item`, `#removeButton`, `getBoundingClientRect()`, `stage:'ok'`} {
		if !strings.Contains(script, fragment) {
			t.Fatalf("geometry script is missing %q: %s", fragment, script)
		}
	}
	if strings.Contains(script, `.click(`) || strings.Contains(script, `dispatchEvent(`) {
		t.Fatalf("geometry script must not trigger page input: %s", script)
	}
}

func TestExtensionUninstallGeometryEscapesExtensionID(t *testing.T) {
	const id = `x";throw new Error("injected"); //`
	script, err := extUninstallGeometryScript(id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, `const id="x\";throw new Error(\"injected\"); //";`) {
		t.Fatalf("extension id was not JSON-quoted in the geometry script: %s", script)
	}
}

func TestExtensionUninstallGeometryChoosesRoundedButtonCenter(t *testing.T) {
	box := extUninstallGeometry{Stage: "ok", X: 120.4, Y: 310.6, Width: 80, Height: 32}
	x, y, err := extUninstallClickPoint(box)
	if err != nil || x != 120 || y != 311 {
		t.Fatalf("click point = (%d,%d), err=%v; want rounded center (120,311)", x, y, err)
	}
	for _, invalid := range []extUninstallGeometry{
		{Stage: "remove_button_missing", X: 120, Y: 310, Width: 80, Height: 32},
		{Stage: "ok", X: extUninstallViewWidth, Y: 10, Width: 80, Height: 32},
		{Stage: "ok", X: 120, Y: 310, Width: 0, Height: 32},
	} {
		if _, _, err := extUninstallClickPoint(invalid); err == nil {
			t.Fatalf("invalid geometry was accepted: %+v", invalid)
		}
	}
}

func TestExtensionUninstallConfirmationRefusalKeepsTypedCodeAndNativeCause(t *testing.T) {
	err := chromeUninstallConfirmationRefusal("Chrome uninstall confirmation remained open")
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeBrowserExtensionRefused ||
		typed.CauseType != seam.RefusalDependencyUnavailable ||
		typed.UnderlyingCause.Source != "cef.extensions.uninstall" ||
		typed.UnderlyingCause.Type != "chrome_confirmation_unavailable" {
		t.Fatalf("uninstall confirmation refusal = %#v", err)
	}
}

func TestExtensionUninstallTimeoutAndUnknownOutcomeKeepDistinctCauses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		cause string
	}{
		{"timeout", chromeUninstallConfirmationTimeout("timed out"), "chrome_confirmation_timed_out"},
		{"unknown", chromeUninstallOutcomeUnknown("unknown"), "chrome_confirmation_outcome_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var typed seam.TypedError
			if !errors.As(tc.err, &typed) || typed.Code != seam.CodeBrowserExtensionRefused || typed.UnderlyingCause.Type != tc.cause {
				t.Fatalf("typed refusal = %#v; want cause %q", tc.err, tc.cause)
			}
		})
	}
}
