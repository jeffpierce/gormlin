package credentialauthority

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxText = 256

func bounded(value string, limit int) bool {
	return value != "" && len(value) <= limit && !strings.ContainsAny(value, "\x00\r\n")
}

func validateCommandID(commandID string) error {
	if !bounded(commandID, maxText) {
		return validationFailure("command_id_bounded")
	}
	return nil
}

func validateRevision(revision seam.ConfigRevision) error {
	if revision.IsZero() {
		return validationFailure("config_revision_missing")
	}
	if len(revision.String()) > maxText {
		return validationFailure("config_revision_bounded")
	}
	return nil
}

func validateLocator(locator Locator) error {
	if !bounded(locator.Kind, maxText) || (locator.Path == "" && locator.EnvName == "") || (locator.Path != "" && locator.EnvName != "") {
		return validationFailure("source_locator_shape")
	}
	if locator.Path != "" && !bounded(locator.Path, MaxLocatorBytes) {
		return validationFailure("source_locator_path")
	}
	if locator.EnvName != "" && !bounded(locator.EnvName, maxText) {
		return validationFailure("source_locator_env")
	}
	if id := locator.ExpectedChatGPTAccountID; id != "" && (len(id) > maxText || !utf8.ValidString(id) || strings.TrimSpace(id) != id || strings.IndexFunc(id, unicode.IsControl) >= 0) {
		return validationFailure("source_expected_chatgpt_account_shape")
	}
	return nil
}

func validateSourceRequest(request EnrollSourceRequest) error {
	if err := validateRevision(request.ConfigRevision); err != nil {
		return err
	}
	if request.ExpectedSourceRevision != 0 || !bounded(request.SourceID, maxText) || !bounded(request.AccountID, maxText) || !bounded(request.Kind, maxText) {
		return validationFailure("source_coordinates")
	}
	if request.Ownership != OwnershipVendorObserver {
		return holdError("HOLD-CREDENTIAL-CHILD-MUTATION-FENCE-001", "qualify a source mutation owner before enrollment", "source ownership is held")
	}
	return validateLocator(request.Locator)
}

func validateReferenceRequest(request RegisterReferenceRequest) error {
	if err := validateRevision(request.ConfigRevision); err != nil {
		return err
	}
	if request.ExpectedReferenceRevision < 0 || !bounded(request.ReferenceID, maxText) || !bounded(request.AccountID, maxText) || !bounded(request.SourceID, maxText) {
		return validationFailure("reference_coordinates")
	}
	if len(request.Grants) == 0 {
		return validationFailure("grant_required")
	}
	seen := make(map[string]struct{}, len(request.Grants))
	for _, grant := range request.Grants {
		if err := validateGrant(grant); err != nil {
			return err
		}
		key := grant.RouteInstanceID + "\x00" + string(grant.Mode)
		if _, ok := seen[key]; ok {
			return validationFailure("grant_duplicate")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateGrant(grant Grant) error {
	if !bounded(grant.RouteInstanceID, maxText) || !bounded(grant.RouteTypeID, maxText) || !bounded(grant.ExpectedCredentialClass, maxText) {
		return validationFailure("grant_coordinates")
	}
	if grant.Mode != seam.ExecutionModeOrdinary && grant.Mode != seam.ExecutionModeNativeAgent {
		return validationFailure("grant_mode")
	}
	return nil
}

func validateInvalidateRequest(request InvalidateRequest) error {
	if err := validateRevision(request.ConfigRevision); err != nil {
		return err
	}
	if request.ExpectedReferenceRevision <= 0 || !bounded(request.ReferenceID, maxText) {
		return validationFailure("invalidate_coordinates")
	}
	if request.Reason != "" && !bounded(request.Reason, maxText) {
		return validationFailure("invalidate_reason")
	}
	return nil
}

func validateReplaceSourceRequest(request ReplaceSourceRequest) error {
	if err := validateRevision(request.ConfigRevision); err != nil {
		return err
	}
	if request.ExpectedSourceRevision <= 0 || !bounded(request.SourceID, maxText) || !bounded(request.Kind, maxText) {
		return validationFailure("replace_coordinates")
	}
	if request.AccountID != "" && !bounded(request.AccountID, maxText) {
		return validationFailure("replace_account")
	}
	if request.Ownership != OwnershipVendorObserver {
		return holdError("HOLD-CREDENTIAL-CHILD-MUTATION-FENCE-001", "qualify a source mutation owner before replacement", "source ownership is held")
	}
	return validateLocator(request.Locator)
}

func validateResolveRequest(request ResolveRequest, qualifications map[string]CredentialQualification) error {
	if err := validateRevision(request.ConfigRevision); err != nil {
		return err
	}
	if request.ExpectedSourceRevision <= 0 || request.ExpectedReferenceRevision <= 0 || request.ExpectedGrantRevision <= 0 {
		return validationFailure("resolve_expected_revisions")
	}
	if !bounded(request.ReferenceID, maxText) || !bounded(request.AccountID, maxText) || !bounded(request.RouteInstanceID, maxText) || !bounded(request.RouteTypeID, maxText) || !bounded(request.ExpectedCredentialClass, maxText) {
		return validationFailure("resolve_coordinates")
	}
	if err := validateGrant(Grant{RouteInstanceID: request.RouteInstanceID, RouteTypeID: request.RouteTypeID, Mode: request.Mode, ExpectedCredentialClass: request.ExpectedCredentialClass}); err != nil {
		return err
	}
	if _, ok := qualifications[request.ExpectedCredentialClass]; !ok {
		return holdError("HOLD-CREDENTIAL-CHILD-MUTATION-FENCE-001", "qualify the requested credential class with the route descriptor", "credential class qualification is absent")
	}
	if request.ExpectedGeneration != nil && *request.ExpectedGeneration <= 0 {
		return validationFailure("resolve_generation")
	}
	if request.HistoricalGeneration != nil && *request.HistoricalGeneration <= 0 {
		return validationFailure("resolve_historical_generation")
	}
	if request.ExpectedGeneration != nil && request.HistoricalGeneration != nil && *request.ExpectedGeneration != *request.HistoricalGeneration {
		return validationFailure("resolve_generation_alias")
	}
	return nil
}

func marshalLocator(locator Locator) (string, error) {
	if err := validateLocator(locator); err != nil {
		return "", err
	}
	b, err := json.Marshal(locator)
	if err != nil || len(b) > MaxLocatorBytes {
		return "", validationFailure("source_locator_bounded")
	}
	return string(b), nil
}
