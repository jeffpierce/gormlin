package providerconfig

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FullInputWindowVendorID is the one vendor whose documented long-context
// price tiers the shared budget consults (internal/provider/openai/
// documentedlimits). An opt-in on any other vendor's account would be inert,
// so it is refused rather than silently ignored.
const FullInputWindowVendorID = seam.ProviderVendorOpenAI

// FullInputWindowAccounts lists, in graph order, the accounts that opted into
// the full documented input window. It is the projection admission reads.
func FullInputWindowAccounts(d Desired) []seam.OpaqueID {
	var out []seam.OpaqueID
	for _, account := range d.Accounts {
		if account.FullInputWindow {
			out = append(out, seam.OpaqueID(account.ID))
		}
	}
	return out
}

// validateFullInputWindow refuses the opt-in on a non-OpenAI account. The
// Admin patch and a watched-file edit of providers both reach this check.
func validateFullInputWindow(r *ValidationReport, d Desired) {
	for i, account := range d.Accounts {
		if account.FullInputWindow && account.VendorID != FullInputWindowVendorID {
			r.errorf(ErrorSchema, fmt.Sprintf("accounts[%d].full_input_window", i),
				"full_input_window applies only to OpenAI accounts (%s), not %q", FullInputWindowVendorID, account.VendorID)
		}
	}
}
