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
