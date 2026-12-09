//go:build windows || darwin || linux

package cef

import (
	"runtime"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) extensionUninstallRefusal(id, cause, message string) error {
	h.log.Warn("cef.extensions.uninstall_refused", "module", moduleBrowser, "receipt", true,
		"extension_id", id, "platform", runtime.GOOS, "cause", cause, "error", message)
	return seam.TypedError{Code: seam.CodeBrowserExtensionRefused, Message: message,
		CauseType:       seam.RefusalDependencyUnavailable,
		UnderlyingCause: seam.UnderlyingCause{Source: "cef.extensions.uninstall", Type: cause}}
}

func chromeUninstallConfirmationRefusal(message string) error {
	if message == "" {
		message = "Chrome's uninstall confirmation outcome is unavailable"
	}
	return uninstallTypedRefusal(message, "chrome_confirmation_unavailable")
}

func chromeUninstallConfirmationTimeout(message string) error {
	return uninstallTypedRefusal(message, "chrome_confirmation_timed_out")
}

func chromeUninstallOutcomeUnknown(message string) error {
	return uninstallTypedRefusal(message, "chrome_confirmation_outcome_unknown")
}

func uninstallTypedRefusal(message, cause string) error {
	return seam.TypedError{Code: seam.CodeBrowserExtensionRefused, Message: message,
		CauseType:       seam.RefusalDependencyUnavailable,
		UnderlyingCause: seam.UnderlyingCause{Source: "cef.extensions.uninstall", Type: cause}}
}
