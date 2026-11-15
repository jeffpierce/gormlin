package providerhost

// Only identical resolved inputs may share an in-flight listing. Output
// observation metadata is deliberately excluded.
func sameAccountListingIdentity(a, b SourceModelsAccountRoute) bool {
	return a.AccountID == b.AccountID && a.RouteInstanceID == b.RouteInstanceID &&
		a.RouteTypeID == b.RouteTypeID && a.RouteGeneration == b.RouteGeneration &&
		a.ConfigRevision == b.ConfigRevision && a.CredentialReferenceID == b.CredentialReferenceID &&
		a.CredentialGeneration == b.CredentialGeneration && a.BaseURL == b.BaseURL && a.Executable == b.Executable
}

func accountFlightCause(same bool) string {
	if same {
		return "identical_request_in_flight"
	}
	return "changed_identity_waiting_to_retry"
}
