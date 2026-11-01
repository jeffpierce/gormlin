package config

// PrivateProviderSourcePlan is intentionally separate from Desired. Locator
// metadata is for the later source authority and must not enter provider JSON.
type PrivateProviderSourcePlan struct {
	SourceID    string
	AccountID   string
	VendorID    string
	Kind        string
	Ownership   string
	LocatorPath string
}
