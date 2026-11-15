package codex

// Keep actionable managed-home admission failures in retained recovery without
// projecting arbitrary OS messages or changing qualification/replay decisions.
func managedRecoveryOpenReason(err error, fallback string) string {
	typed, ok := managedTypedFailure(err)
	if !ok || typed.UnderlyingCause.Source != "provider.codex.managedhome" {
		return fallback
	}
	switch typed.UnderlyingCause.Type {
	case "home_storage_changed":
		return "managed_home_changed_reopen_required"
	case "home_publication_sync_pending", "home_metadata_sync_pending", "home_alias_sync_pending":
		return "managed_home_publication_sync_pending"
	case "home_directory_identity_unavailable", "home_directory_identity_unobserved":
		return "managed_home_identity_unavailable"
	default:
		return fallback
	}
}
