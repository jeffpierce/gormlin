package providerconfig

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ImageGenerationVendorID is the one vendor whose hosted image generation tool
// Gormlin offers (the OpenAI Responses image_generation tool). An opt-in on any
// other vendor's account would be inert, so it is refused rather than ignored.
const ImageGenerationVendorID = seam.ProviderVendorOpenAI

// ImageGenerationAccounts lists, in graph order, the accounts that opted into
// hosted image generation. It is the projection admission reads.
func ImageGenerationAccounts(d Desired) []seam.OpaqueID {
	var out []seam.OpaqueID
	for _, account := range d.Accounts {
		if account.ImageGeneration {
			out = append(out, seam.OpaqueID(account.ID))
		}
	}
	return out
}

// validateImageGeneration refuses the opt-in on a non-OpenAI account. The
// Admin patch and a watched-file edit of providers both reach this check.
func validateImageGeneration(r *ValidationReport, d Desired) {
	for i, account := range d.Accounts {
		if account.ImageGeneration && account.VendorID != ImageGenerationVendorID {
			r.errorf(ErrorSchema, fmt.Sprintf("accounts[%d].image_generation", i),
				"image_generation applies only to OpenAI accounts (%s), not %q", ImageGenerationVendorID, account.VendorID)
		}
	}
}
