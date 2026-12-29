package seam

import "strings"

// CompatModelRate is one model's price for an OpenAI-compatible account.
type CompatModelRate struct {
	Model string
	Price ModelListedPrice
}

// Reasons a price the host states cannot be worked out for a request: part of
// the request's cost is then not known, and is said so, never guessed.
const (
	PriceDependsOnTime     = "price_depends_on_time"
	PriceConditionUnknown  = "price_condition_unknown"
	PriceUnreadable        = "price_unreadable"
	PriceReasoningDiffers  = "reasoning_price_differs"
	PriceRequestNotCounted = "request_price_not_counted"
	PriceImageDiffers      = "image_price_differs"
	// DeepSeek: in peak hours the price is double except on Chinese public
	// holidays, and its page does not say which time counts for a request that
	// ran across a change.
	PricePeakHour   = "peak_hour_not_counted"
	PricePeakChange = "peak_change_not_counted"
)

// PriceStatedNotApplied says whether every missing category is a price the
// host does state: such a model has a price, though not a sum for a request.
func PriceStatedNotApplied(missing []string) bool {
	for _, category := range missing {
		stated := false
		for _, reason := range []string{PriceDependsOnTime, PriceConditionUnknown, PriceUnreadable, PriceReasoningDiffers, PriceRequestNotCounted, PriceImageDiffers, PricePeakHour, PricePeakChange} {
			stated = stated || strings.HasSuffix(category, reason)
		}
		if !stated {
			return false
		}
	}
	return len(missing) > 0
}

// CompatRatePublisher receives an account's rates whenever its model listing
// is read. Publishing an empty list means the account states no price.
// PublishCompatSource says instead that the account's models are priced by a
// published source pricing tracks (PricingSourceFireworks and the others): its requests are
// valued from that source's snapshot, every rate it publishes included. A
// later PublishCompatRates for the account replaces this.
type CompatRatePublisher interface {
	PublishCompatRates(accountID, source string, rates []CompatModelRate)
	PublishCompatSource(accountID, vendor string)
}

// CompatEveryModel is the Model of an account's typed price: one rate that
// prices every model of that account, as its settings say, whether or not a
// model listing has been read.
const CompatEveryModel = "*"

// Rate sources: who stated the rate.
const (
	CompatRateSourceListing   = "provider_listing"
	CompatRateSourceOperator  = "operator_typed"
	CompatRateSourcePublished = "published_page"
)

// PricingVendorForCompatAccount is the per-account pricing identity: two
// accounts on different hosts never share a price table even for one model id.
func PricingVendorForCompatAccount(accountID string) string {
	return PricingSourceOpenAICompat + ":" + accountID
}
