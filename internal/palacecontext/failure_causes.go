package palacecontext

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// These codes cross into model context. Never include arbitrary error text.
func workspaceRouteCause(status string, err error) string {
	if errors.Is(err, errProfileCaptureUnavailable) {
		return "bootstrap_profile_capture_unavailable"
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		switch typed.UnderlyingCause.Type {
		case "bootstrap_unknown_profile", "bootstrap_scope_invalid", "bootstrap_profiles_unavailable", seam.PalaceProfileRoleRoutingUnresolved:
			return typed.UnderlyingCause.Type
		}
	}
	switch status {
	case "workspace_file_invalid", "workspace_route_invalid":
		return status
	default:
		return "workspace_routing_invalid"
	}
}

func personalFailureCause(cause string) string {
	switch cause {
	case "catalog_owner_unavailable", "first_use_unavailable", "personal_target_mismatch",
		"personal_database_store_unavailable", "personal_database_identity_missing", "personal_database_existing_unavailable":
		return cause
	default:
		return "first_use_unavailable"
	}
}
