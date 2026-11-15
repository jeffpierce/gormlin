package seam

// BrowserSecureStatus is the secure-tab state the shell shows: what a secure
// tab may reach, whether its cookies outlive the session, and the latest
// secure-tab notice. The host always sends it once the browser is attached.
type BrowserSecureStatus struct {
	Save *BrowserSecureSaveStatus `json:"save,omitempty"`
	// Reach is the reach state: "unrestricted" while SSO is not configured;
	// the SSO leaf supplies its own states (for example "signed_in").
	Reach string `json:"reach"`
	// ReachCause is a stable snake_case code, e.g. "sso_not_configured".
	ReachCause string `json:"reach_cause,omitempty"`
	// ReachLabel is the operator text, e.g. "Reach: unrestricted (SSO not configured)".
	ReachLabel string `json:"reach_label"`
	// Cookies is "sealed" (persistent ones kept in the encrypted jar),
	// "memory_only" (no jar: they end with the secure session), "incognito"
	// (SSO not configured: nothing is kept) or "pending" (no secure session
	// yet, or its jar is still loading).
	Cookies string `json:"cookies"`
	// CookiesLabel is operator text, present only when cookies are not sealed.
	CookiesLabel string `json:"cookies_label,omitempty"`
	// Notice is the latest secure-tab notice; a new ID is a new notice.
	Notice *BrowserSecureNotice `json:"notice,omitempty"`
}

// BrowserSecureNotice is one secure-tab message for the operator, such as a
// refused download. Code is one of the stable refusal codes.
type BrowserSecureNotice struct {
	ID      string `json:"id"`
	Code    string `json:"code"`
	Message string `json:"message"`
	TabID   string `json:"tab_id,omitempty"`
}
