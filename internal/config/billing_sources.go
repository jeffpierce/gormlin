package config

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const billingSourceLimit = 32

func cloneBillingSources(sources []seam.BillingSourceConfig) []seam.BillingSourceConfig {
	if sources == nil {
		return nil
	}
	out := make([]seam.BillingSourceConfig, len(sources))
	for i, source := range sources {
		out[i] = source
		out[i].ProjectIDs = cloneStrings(source.ProjectIDs)
		out[i].APIKeyIDs = cloneStrings(source.APIKeyIDs)
		out[i].WorkspaceIDs = cloneStrings(source.WorkspaceIDs)
	}
	return out
}

func applyBillingSourcesPatch(sources []seam.BillingSourceConfig) ([]seam.BillingSourceConfig, error) {
	if err := validateBillingSources(sources); err != nil {
		return nil, invalidPolicy(err.Error())
	}
	if sources == nil {
		return []seam.BillingSourceConfig{}, nil
	}
	return cloneBillingSources(sources), nil
}

func validateBillingSources(sources []seam.BillingSourceConfig) error {
	if len(sources) > billingSourceLimit {
		return fmt.Errorf("billing_sources contains more than %d sources", billingSourceLimit)
	}
	seen := make(map[string]struct{}, len(sources))
	for i, source := range sources {
		field := fmt.Sprintf("billing_sources[%d]", i)
		if !validBillingText(source.ID, 128) {
			return fmt.Errorf("%s.id must be a unique, nonblank, unpadded identifier of at most 128 characters", field)
		}
		if _, ok := seen[source.ID]; ok {
			return fmt.Errorf("%s.id is duplicated", field)
		}
		seen[source.ID] = struct{}{}
		if !validBillingText(source.Label, 128) || !validBillingText(source.VendorID, 128) {
			return fmt.Errorf("%s.label and vendor_id must be nonblank, unpadded text of at most 128 characters", field)
		}
		if !mcpEnvName.MatchString(source.CredentialEnvironment) {
			return fmt.Errorf("%s.credential_environment must be an environment variable name", field)
		}
		if source.OrganizationID != "" && !validBillingText(source.OrganizationID, 256) {
			return fmt.Errorf("%s.organization_id must be unpadded text of at most 256 characters", field)
		}
		for _, ids := range []struct {
			name   string
			values []string
		}{{"project_ids", source.ProjectIDs}, {"api_key_ids", source.APIKeyIDs}, {"workspace_ids", source.WorkspaceIDs}} {
			if err := validateBillingIDs(field+"."+ids.name, ids.values); err != nil {
				return err
			}
		}
		switch source.VendorID {
		case "VENDOR-OPENAI":
			if len(source.WorkspaceIDs) != 0 {
				return fmt.Errorf("%s.workspace_ids are not supported for VENDOR-OPENAI", field)
			}
		case "VENDOR-ANTHROPIC":
			if len(source.ProjectIDs) != 0 || len(source.APIKeyIDs) != 0 {
				return fmt.Errorf("%s supports only workspace_ids for VENDOR-ANTHROPIC", field)
			}
		default:
			if len(source.ProjectIDs)+len(source.APIKeyIDs)+len(source.WorkspaceIDs) != 0 {
				return fmt.Errorf("%s filters cannot be validated until vendor %q has a supported importer", field, source.VendorID)
			}
		}
	}
	return nil
}

func validateBillingIDs(field string, values []string) error {
	if len(values) > 128 {
		return fmt.Errorf("%s contains more than 128 identifiers", field)
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if !validBillingText(value, 256) {
			return fmt.Errorf("%s values must be nonblank, unpadded identifiers of at most 256 characters", field)
		}
		if _, ok := seen[value]; ok {
			return fmt.Errorf("%s contains a duplicate identifier", field)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func validBillingText(value string, limit int) bool {
	return value != "" && len(value) <= limit && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\r\n\x00")
}
