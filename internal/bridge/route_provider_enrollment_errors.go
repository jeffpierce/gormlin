package bridge

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const providerEnrollmentPayloadLimit = 16 << 10
const providerEnrollmentCredentialRefreshMessage = "The selected subscription account needs a credential refresh. Refresh it in the owning vendor app, then Retry same enrollment."
const providerEnrollmentNativeUnavailableMessage = "The selected Codex executable is unavailable. Restore or install it at the exact recorded path, then Retry same enrollment. To choose a different path, read current provider state and clear the retained request first."
const providerEnrollmentNativeMismatchMessage = "This host has already prepared a different Codex executable. Existing work keeps its original executable. Use that same path, or restart Gormlin before preparing a different executable when no enabled Codex route conflicts."

func enrollmentText(value string, limit int, required bool) bool {
	if !utf8.ValidString(value) || len(value) > limit || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	return !required || strings.TrimSpace(value) != ""
}

func providerEnrollmentError(err error) (seam.Code, string) {
	code := typedCode(err, seam.CodeRouteUnavailable)
	if code == seam.CodeRouteUnavailable {
		switch providerEnrollmentCause(err) {
		case "enrollment_process_unavailable", "binary_unavailable":
			return code, providerEnrollmentNativeUnavailableMessage
		case "codex_executable_mismatch":
			return code, providerEnrollmentNativeMismatchMessage
		}
	}
	if code == seam.CodeCredentialUnavailable && providerEnrollmentCause(err) == "credential_refresh_required" {
		return code, providerEnrollmentCredentialRefreshMessage
	}
	switch code {
	case seam.CodeConfigStale:
		return code, "Configuration changed before provider enrollment. Keep the exact command and request, refresh, then retry or read back."
	case seam.CodeConfigConflict, seam.CodeCommitConflict:
		return code, "Provider enrollment could not be confirmed after a configuration conflict. Keep the exact command and request for retry or readback."
	case seam.CodeProtocolUnqualified:
		return code, "Provider enrollment was refused by host validation. Keep the exact command and request; no replacement command was created."
	default:
		return code, "Provider enrollment was not confirmed. Keep the exact command and request for retry or readback; no replacement command was created."
	}
}

func providerEnrollmentCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	return "controller_unavailable"
}
