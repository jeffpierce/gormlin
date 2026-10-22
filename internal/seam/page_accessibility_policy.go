package seam

// PageAccessibilityPolicy is the operator's paired default for page transforms
// and generated alt text. Empty is unanswered; accepting setup selects auto,
// declining selects none. Per-site overrides remain browser-owned.
const (
	PageAccessibilityUnset = ""
	PageAccessibilityAuto  = "auto"
	PageAccessibilityNone  = "none"
)

func ValidPageAccessibilityPolicy(value string) bool {
	return value == PageAccessibilityUnset || value == PageAccessibilityAuto || value == PageAccessibilityNone
}
