package pricing

import "github.com/jeffpierce/gormlin/internal/seam"

// ollamaRateMatchesModel matches an Ollama published rate row to a request's
// vendor model. Rows joined to the model inventory carry the daemon's exact
// ID ("glm-5.3-flash:cloud"). A snapshot taken before any inventory existed
// carries only the published name ("glm-5.3-flash"). The rc.2 witness found
// all 69 rows unjoined, so every estimate fell through to
// "no_exact_model_rate_row". Both forms name the same published price.
func ollamaRateMatchesModel(rate *seam.PricingRate, vendorModelID string) bool {
	if rate == nil || rate.VendorID != "ollama" || vendorModelID == "" {
		return false
	}
	if rate.VendorModelID != "" {
		return rate.VendorModelID == vendorModelID
	}
	return rate.ModelDisplayName != "" && rate.ModelDisplayName == ollamaPricingModelID(vendorModelID)
}
