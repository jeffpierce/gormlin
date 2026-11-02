package seam

// PageAccessibilityPolicy is the operator's paired default for page transforms
// and generated alt text. Empty is unanswered; accepting setup selects auto,
// declining selects none. Per-site overrides remain browser-owned.
type PageAccessibilityPolicy string

const (
	PageAccessibilityUnset PageAccessibilityPolicy = ""
	PageAccessibilityAuto  PageAccessibilityPolicy = "auto"
	PageAccessibilityNone  PageAccessibilityPolicy = "none"
)

// OnboardingPreference is the operator's stored answer to first-run setup.
type OnboardingPreference string

const (
	OnboardingUnset     OnboardingPreference = ""
	OnboardingCompleted OnboardingPreference = "completed"
	OnboardingSkipped   OnboardingPreference = "skipped"
)

func ValidPageAccessibilityPolicy(value PageAccessibilityPolicy) bool {
	return value == PageAccessibilityUnset || value == PageAccessibilityAuto || value == PageAccessibilityNone
}
