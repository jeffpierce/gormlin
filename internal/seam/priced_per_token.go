package seam

// Billing classes a lane's spend can be in (providerconfig's billing classes).
const (
	BillingClassMeteredAPI   = "metered-api"
	BillingClassSubscription = "subscription"
	BillingClassLocal        = "local"
)

// PricedPerToken is the one rule for which lanes a money ceiling measures and
// stops: a lane whose use is charged at a published per-token price. A metered
// API lane is. So is Ollama's cloud, although its routes are in the
// subscription class: its monthly plan is a dollar allowance drawn down at
// Ollama's published per-token prices. A model run on this computer (class
// "local") is not, and neither is any other subscription, which limits use
// instead of charging per token. Usage valuation prices each Ollama request
// by where it ran, so a local model reached through the signed-in relay costs
// nothing.
func PricedPerToken(vendorID, intendedClass string) bool {
	switch intendedClass {
	case BillingClassMeteredAPI:
		return true
	case BillingClassSubscription:
		vendor, _ := PricingSourceVendorID(vendorID)
		return vendor == PricingSourceOllama
	}
	return false
}

// MayBePricedPerToken is PricedPerToken for a lane known only by its scope,
// which names no vendor: false when no vendor makes its class priced per
// token. Ollama is priced per token in every class any vendor is, so it
// stands for the widest case; the lane's requests then decide, each by
// PricedPerToken with its own vendor.
func MayBePricedPerToken(intendedClass string) bool {
	return PricedPerToken(ProviderVendorOllama, intendedClass)
}
