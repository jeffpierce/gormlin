package seam

// PagePermissionRule is one ordinary stored operator decision for a web page's
// permission request, keyed by exact origin and permission name. Secure-session
// choices are separate in-memory generation-owned state, never seeded by these
// rules. See contracts/catalog/browser-page-consent.v1.md.
// Decision is "allow" (Always allow) or "block".
type PagePermissionRule struct {
	Origin     string `json:"origin"`
	Permission string `json:"permission"`
	Decision   string `json:"decision"`
}

// PagePermissionEdit sets or clears one rule. An empty Decision removes the
// rule so the next request prompts again.
type PagePermissionEdit struct {
	Origin     string               `json:"origin"`
	Permission string               `json:"permission"`
	Decision   PagePermissionChoice `json:"decision,omitempty"`
}

// PagePermissionChoice is the decision an edit stores; empty clears the rule.
type PagePermissionChoice string

const (
	PagePermissionChoiceClear PagePermissionChoice = ""
	PagePermissionChoiceAllow PagePermissionChoice = "allow"
	PagePermissionChoiceBlock PagePermissionChoice = "block"
)
