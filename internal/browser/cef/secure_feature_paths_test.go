package cef

import (
	"os"
	"strings"
	"testing"
)

func readShimSource(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Secure lifecycle clients must use CEF's ordinary dialog handler path; the
// proxy forwards get_dialog_handler from its backing client.
func TestSecureFileChooserUsesOrdinaryDialogPath(t *testing.T) {
	client := readShimSource(t, "shim_lifecycle_client.c")
	quarantine := readShimSource(t, "shim_devtools_quarantine.c")
	if !strings.Contains(client, "FORWARD(audio) FORWARD(command) FORWARD(context_menu) FORWARD(dialog)") {
		t.Fatal("lifecycle client no longer forwards the ordinary dialog handler")
	}
	if strings.Contains(client, "get_dialog_handler=shim_secure_file_dialog_handler") ||
		strings.Contains(quarantine, "get_dialog_handler") {
		t.Fatal("Secure-specific file chooser handler still overrides CEF's ordinary path")
	}
	if _, err := os.Stat("shim_secure_file_dialog_windows.c"); err == nil {
		t.Fatal("Secure file chooser cancellation shim still exists")
	}
}

// The Views shell ignores popup window_info. Secure popups without a custom
// frame are admitted, protected by the transient pre-show hook, then checked
// again when their native browser is adopted.
func TestViewsSecurePopupUsesCaptureGateInsteadOfFrameRequirement(t *testing.T) {
	admission := readShimSource(t, "shim_popup_admission.c")
	popup := readShimSource(t, "shim_popup.c")
	transients := readShimSource(t, "shim_secure_transients_windows.c")
	if strings.Contains(admission, "!as_tab && !needs_frame && source && source->profile") {
		t.Fatal("Views-hosted Secure popup is still refused for lacking a Gormlin frame")
	}
	if !strings.Contains(popup, "shim_secure_capture_hwnd_gate(root, entry->popup.opener_handle, id,") ||
		!strings.Contains(popup, "if (!protected) {") ||
		!strings.Contains(popup, "refusal = \"capture_unprotected\"") ||
		!strings.Contains(popup, "shown = SHIM_POPUP_FRAME_REFUSED") ||
		!strings.Contains(popup, "shim_lifecycle_presented(browser)") {
		t.Fatal("native Secure popup adoption does not use the capture gate and typed refusal cause")
	}
	if !strings.Contains(transients, "affinity != SHIM_WDA_EXCLUDEFROMCAPTURE") ||
		!strings.Contains(transients, "if (apply_exclusion(hwnd, profile))") ||
		!strings.Contains(transients, "WM_WINDOWPOSCHANGING") {
		t.Fatal("Secure native popup lacks a pre-show capture check")
	}
}
