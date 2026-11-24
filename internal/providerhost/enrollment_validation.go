package providerhost

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxEnrollmentBytes = 16 << 10
	maxEnrollmentText  = 256
	maxEnrollmentURL   = 2048
)

// ValidateProviderEnrollment is intentionally independent of the controller;
// bridge code may use it for the same bounded request checks, while the
// controller still repeats the checks at its authority boundary.
func ValidateProviderEnrollment(r seam.ProviderEnrollment) error {
	return validateEnrollment(r, true)
}

func ValidateProviderRouteEnrollment(r seam.ProviderRouteEnrollment) error {
	if len(mustJSON(r)) > maxEnrollmentBytes {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_request_capacity")
	}
	legacy := seam.ProviderEnrollment{CommandID: r.CommandID, ExpectedRevision: r.ExpectedRevision, RouteTypeID: r.RouteTypeID, ExecutionMode: r.ExecutionMode, NativeExecutable: r.NativeExecutable, NativeInstallationPath: r.NativeInstallationPath, AccountID: r.AccountID, AccountLabel: r.AccountLabel, AccountPurpose: r.AccountPurpose, BillingLaneID: r.BillingLaneID, BillingLaneLabel: r.BillingLaneLabel, RouteInstanceID: r.RouteInstanceID, RouteLabel: r.RouteLabel, CredentialSourceID: r.CredentialSourceID, CredentialSourceKind: r.CredentialSourceKind, CredentialReferenceID: r.CredentialReferenceID, BaseURL: r.BaseURL, EnvironmentName: r.EnvironmentName, LocalOnly: r.LocalOnly, RouteSettings: r.RouteSettings}
	return validateEnrollment(legacy, false)
}

func validateEnrollment(r seam.ProviderEnrollment, requireModel bool) error {
	ids := []string{string(r.CommandID), r.RouteTypeID, r.AccountID, r.BillingLaneID, r.RouteInstanceID, r.CredentialSourceID, r.CredentialReferenceID}
	if requireModel {
		ids = append(ids, r.ModelBindingID, r.VendorModelID)
	}
	for _, value := range ids {
		if !enrollmentID(value) {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_request_invalid")
		}
	}
	if r.CredentialSourceKind != "" && !enrollmentID(r.CredentialSourceKind) {
		// An optional field, but a stated one is a registered source kind
		// identifier. enrollmentRouteForRequest below refuses a value that is not
		// registered for the named route.
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_request_invalid")
	}
	labels := []string{r.AccountLabel, r.AccountPurpose, r.BillingLaneLabel, r.RouteLabel}
	if requireModel {
		labels = append(labels, r.BindingLabel)
	}
	for _, value := range labels {
		if !enrollmentLabel(value) {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_request_invalid")
		}
	}
	if len(r.RouteSettings) > 0 && r.RouteTypeID != providerconfig.RouteTypeOpenAICompatHTTP && r.RouteTypeID != "openai.compat.http" {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_route_settings_unexpected")
	}
	if len(r.BaseURL) == 0 || len(r.BaseURL) > maxEnrollmentURL || !utf8.ValidString(r.BaseURL) || strings.IndexFunc(r.BaseURL, unicode.IsControl) >= 0 {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_request_invalid")
	}
	// The host resolves the current configuration at enrollment. A client may
	// include an observed revision, but it is not a prerequisite for connecting
	// an account.
	if r.ExecutionMode == "" {
		r.ExecutionMode = seam.ExecutionModeOrdinary
	}
	route, ok := enrollmentRouteForRequest(r)
	if !ok || route.local != r.LocalOnly || !route.descriptor.Allows(r.ExecutionMode) || route.native != (r.ExecutionMode == seam.ExecutionModeNativeAgent) {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_route_invalid")
	}
	if r.NativeExecutable != "" && (!route.native || len(r.NativeExecutable) > maxEnrollmentURL ||
		!utf8.ValidString(r.NativeExecutable) || strings.IndexFunc(r.NativeExecutable, unicode.IsControl) >= 0 || !validExecutable(r.NativeExecutable)) {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_process_path_invalid")
	}
	if r.NativeInstallationPath != "" {
		selection := providerconfig.CodexInstallationForPath(r.NativeInstallationPath)
		if !route.native || len(r.NativeInstallationPath) > maxEnrollmentURL || !filepath.IsAbs(r.NativeInstallationPath) || !utf8.ValidString(r.NativeInstallationPath) ||
			strings.IndexFunc(r.NativeInstallationPath, unicode.IsControl) >= 0 || selection.Validate() != nil {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_installation_path_invalid")
		}
	}
	compat := route.descriptor.ID == providerconfig.RouteTypeOpenAICompatHTTP
	if err := validateCompatRouteSettings(compat, r); err != nil {
		return err
	}
	settings, err := json.Marshal(struct {
		SchemaVersion      int    `json:"schema_version"`
		BaseURL            string `json:"base_url"`
		ProtocolContractID string `json:"protocol_contract_id,omitempty"`
	}{providerconfig.SchemaVersion, r.BaseURL, ""})
	if err != nil || (route.descriptor.Settings == providerconfig.SettingsHTTP && (route.descriptor.ValidateSettings(settings) != nil || func() bool { _, e := decodeHTTPBaseURL(route.descriptor.ID, settings); return e != nil }())) {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_endpoint_invalid")
	}
	u, err := url.Parse(r.BaseURL)
	if err != nil || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_endpoint_invalid")
	}
	pathAllowed := u.Path == "" || u.Path == "/"
	if compat {
		// The compat base URL is stored exactly; its path is part of the host.
		pathAllowed = true
	}
	if route.native {
		// The subscription observer's fixed locator includes /v1. It is not
		// an arbitrary HTTP endpoint or permission to admit other URL paths.
		pathAllowed = u.RawPath == "" && (u.Path == "/v1" || u.Path == "/v1/")
	}
	if !pathAllowed {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_endpoint_invalid")
	}
	if route.local || route.relay {
		if u.Scheme != "http" || !isLoopbackHost(u.Hostname()) || !validLocalEndpointPort(u) {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_local_endpoint_invalid")
		}
		if r.EnvironmentName != "" {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_environment_invalid")
		}
	} else if route.fileSource || route.protectedAPI {
		// The default source policy of these routes admits no environment name;
		// a named variable already selected an explicit environment source above.
		if r.EnvironmentName != "" || r.LocalOnly {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_source_invalid")
		}
		if !compat && strings.TrimRight(r.BaseURL, "/") != enrollmentFixedOrigin(route) {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_endpoint_invalid")
		}
	} else {
		if !validEnvironmentName(r.EnvironmentName) {
			return enrollmentError(seam.CodeCredentialUnavailable, "enrollment_environment_invalid")
		}
		if strings.TrimRight(r.BaseURL, "/") != enrollmentFixedOrigin(route) {
			return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_endpoint_invalid")
		}
	}
	if requireModel && len(mustJSON(r)) > maxEnrollmentBytes {
		return enrollmentError(seam.CodeProtocolUnqualified, "enrollment_request_capacity")
	}
	return nil
}

func enrollmentText(value string) bool {
	return value != "" && len(value) <= maxEnrollmentText && utf8.ValidString(value) && strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) < 0
}

func enrollmentID(value string) bool {
	return enrollmentText(value) && strings.IndexFunc(value, unicode.IsSpace) < 0
}

func enrollmentLabel(value string) bool {
	return value != "" && len(value) <= maxEnrollmentText && utf8.ValidString(value) && strings.TrimSpace(value) != "" && strings.IndexFunc(value, unicode.IsControl) < 0
}

func validEnvironmentName(value string) bool {
	if value == "" || len(value) > maxEnrollmentText || !utf8.ValidString(value) {
		return false
	}
	for i, r := range value {
		if i == 0 {
			if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
				return false
			}
			continue
		}
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	return host == "127.0.0.1" || host == "::1"
}

func validLocalEndpointPort(u *url.URL) bool {
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	port := u.Port()
	if port == "" {
		return true
	}
	number, err := strconv.Atoi(port)
	return err == nil && number > 0 && number <= 65535
}

func mustJSON(value any) []byte {
	raw, _ := json.Marshal(value)
	return raw
}

func enrollmentError(code seam.Code, cause string) error {
	message := "Provider connection failed: " + cause + "."
	switch cause {
	case "enrollment_command_reused":
		message = "This connection attempt was already used for different account details. Start a new connection attempt."
	case "enrollment_identity_exists":
		message = "An account or route with these identifiers already exists."
	case "enrollment_configuration_unavailable":
		message = "Current provider settings could not be read."
	case "enrollment_runtime_unavailable":
		message = "The provider runtime is unavailable."
	case "provider_runtime_not_ready":
		message = "The provider runtime is closed, held, or has not reached the current saved settings. No route was published; the config log records its exact state for this command."
	case "provider_revision_stale", "provider_command_revision_changed", "provider_command_revision_race":
		message = "Provider settings changed during this connection attempt. No route was published, and Gormlin could not apply the account to the new settings."
	case "enrollment_receipt_unconfirmed", "enrollment_readback_unavailable":
		message = "The connection may have been saved, but Gormlin could not confirm its current state."
	case providerconfig.CompatPriceRequiredCause:
		message = providerconfig.CompatPriceRequiredMessage
	}
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "provider-enrollment", Type: cause, Message: message}}
}
