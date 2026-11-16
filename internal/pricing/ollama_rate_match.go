package pricing

import "github.com/jeffpierce/gormlin/internal/seam"

// ollamaRateMatchesModel matches an Ollama published rate row to a request's
// vendor model by the published name both stand for. A row joined to the model
// inventory carries one daemon ID ("gpt-oss:120b-cloud"); a row saved before
// any inventory existed carries only the published name ("gpt-oss:120b"). The
// same model reached by another route has the other form: the signed-in relay
// names it with its cloud tag, the direct cloud API by its published name. Both
// forms name the same published price, so a row joined to one form still
// prices the other; a row joined to both forms is one rate (ollamaCell).
func ollamaRateMatchesModel(rate *seam.PricingRate, vendorModelID string) bool {
	if rate == nil || rate.VendorID != "ollama" || vendorModelID == "" {
		return false
	}
	if rate.VendorModelID == vendorModelID {
		return true
	}
	published := rate.ModelDisplayName
	if rate.VendorModelID != "" {
		published = rate.VendorModelID
	}
	return published != "" && ollamaPricingModelID(published) == ollamaPricingModelID(vendorModelID)
}

// ollamaCell names the cell of Ollama's published table a rate was read from,
// or "" for any other rate. Matched rows from one cell (the same row joined to
// two model IDs) are one rate, not two.
func ollamaCell(rate *seam.PricingRate) string {
	if rate == nil || rate.VendorID != "ollama" || rate.SourceLocator == "" {
		return ""
	}
	return rate.SourceLocator
}
