package seam

// AcceptedProviderSnapshot contains only the generation identity and attribution
// captured before acceptance. It carries no credential material or handle.
// Binding and configuration revision are in the enclosing Accepted record.
type AcceptedProviderSnapshot struct {
	NativeHome            NativeHomeAffinity    `json:"native_home,omitzero"`
	CredentialReferenceID CredentialReferenceID `json:"credential_reference_id"`
	CredentialGeneration  int64                 `json:"credential_generation"`
	EffectiveAuthClass    AuthClass             `json:"effective_auth_class"`
	Metadata              UsageBindingMetadata  `json:"metadata"`
}
