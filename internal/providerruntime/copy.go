package providerruntime

func snapshotOf(b PreparedBinding) BindingSnapshot {
	out := BindingSnapshot{
		Binding: b.Binding, NativeHome: b.NativeHome, Metadata: b.Metadata,
		CredentialReference: b.CredentialReference, CredentialGeneration: b.CredentialGeneration,
		PinID: b.PinID, PinRevision: b.PinRevision, ExpectedAuthClass: b.ExpectedAuthClass,
	}
	if b.CredentialExpiresAt != nil {
		v := *b.CredentialExpiresAt
		out.CredentialExpiresAt = &v
	}
	return out
}

func copyBinding(b PreparedBinding) PreparedBinding {
	out := b
	if b.CredentialExpiresAt != nil {
		v := *b.CredentialExpiresAt
		out.CredentialExpiresAt = &v
	}
	return out
}

func copyKeys(in []ResourceKey) []ResourceKey { return append([]ResourceKey(nil), in...) }

func routeSnapshotOf(s *resourceState) RouteSnapshot {
	out := RouteSnapshot{Key: s.key, AccountID: s.accountID, RouteType: s.routeTypeID,
		CredentialReference: s.credentialReference, CredentialGeneration: s.credentialGeneration}
	if s.credentialExpiresAt != nil {
		v := *s.credentialExpiresAt
		out.CredentialExpiresAt = &v
	}
	return out
}
