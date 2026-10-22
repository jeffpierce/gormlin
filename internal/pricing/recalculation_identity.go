package pricing

import "github.com/jeffpierce/gormlin/internal/seam"

// completeAnthropicModelIdentity recovers an identity omitted only because a
// captured request was valued before its first published snapshot existed.
// The exact vendor model ID must select one consistent identity tuple in that
// snapshot; display-name similarity is never used.
func completeAnthropicModelIdentity(request *seam.PricingEstimateRequest, snapshot seam.PricingSnapshot) {
	if request.VendorID != "anthropic" || request.VendorModelID == "" {
		return
	}
	name, observation := "", seam.OpaqueID("")
	found := false
	for _, rate := range snapshot.Rates {
		if rate.VendorID != "anthropic" || rate.VendorModelID != request.VendorModelID ||
			rate.ModelDisplayName == "" || rate.ModelObservationID == "" {
			continue
		}
		if !found {
			name, observation, found = rate.ModelDisplayName, rate.ModelObservationID, true
			continue
		}
		if name != rate.ModelDisplayName || observation != rate.ModelObservationID {
			return
		}
	}
	if !found || request.ModelDisplayName != "" && request.ModelDisplayName != name ||
		request.ModelObservationID != "" && request.ModelObservationID != observation {
		return
	}
	request.ModelDisplayName, request.ModelObservationID = name, observation
}
