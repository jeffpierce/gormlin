package seam

// Schema names of Admin's "Default browser" row and the Browser stage's
// one-time offer. The bridge registers them; the generated TypeScript wire
// layer exports the same strings.
const (
	SchemaDefaultBrowser       = "gormlin.default_browser.v1"
	SchemaDefaultBrowserAction = "gormlin.default_browser_action.v1"
)

// DefaultBrowserAction is what the operator asked of the default-browser row.
type DefaultBrowserAction string

const (
	// DefaultBrowserMakeDefault starts the OS's own default-browser change.
	DefaultBrowserMakeDefault DefaultBrowserAction = "make_default"
	// DefaultBrowserOfferShown records that the one-time offer was displayed.
	DefaultBrowserOfferShown DefaultBrowserAction = "offer_shown"
	// DefaultBrowserOfferDismiss records that the operator closed the offer.
	DefaultBrowserOfferDismiss DefaultBrowserAction = "offer_dismiss"
)

// DefaultBrowserActionCommand is the command body; the reply is the state read
// back from the OS after the action.
type DefaultBrowserActionCommand struct {
	Action DefaultBrowserAction `json:"action"`
}

// DefaultBrowserMethod is how this OS lets Gormlin become the default.
type DefaultBrowserMethod string

const (
	// DefaultBrowserSettingsConfirm: Gormlin opens the OS settings page and the
	// operator confirms there (Windows 10/11 cannot be changed silently).
	DefaultBrowserSettingsConfirm DefaultBrowserMethod = "settings_confirm"
	// DefaultBrowserSystemPrompt: the OS asks the operator to confirm (macOS).
	DefaultBrowserSystemPrompt DefaultBrowserMethod = "system_prompt"
	// DefaultBrowserDirect: the change is applied by the desktop's own tool (Linux).
	DefaultBrowserDirect DefaultBrowserMethod = "direct"
	// DefaultBrowserNone: this host has no way to do it.
	DefaultBrowserNone DefaultBrowserMethod = "none"
)

// DefaultBrowserState is the OS's answer, read fresh each time and never
// cached: whether Gormlin is registered as a browser, whether it is the
// default, and which handler holds the role when it is not.
type DefaultBrowserState struct {
	Supported  bool                 `json:"supported"`
	Platform   string               `json:"platform"`
	Method     DefaultBrowserMethod `json:"method"`
	Registered bool                 `json:"registered"`
	IsDefault  bool                 `json:"is_default"`
	// Handler is the current default's application name as the OS shows it to
	// people (e.g. "Google Chrome"), never an internal id such as a ProgId.
	Handler string `json:"handler"`
	// Cause is set when the OS could not be read or the host cannot do this.
	Cause string `json:"cause"`
	// RegistrationCause says why Gormlin is not registered as a browser when Registered
	// is false: the cause the host recorded when it tried (or chose not to) at launch.
	RegistrationCause string `json:"registration_cause"`
	// OfferPending is true until the one-time Browser-stage offer was shown.
	OfferPending bool `json:"offer_pending"`
	// Outcome is the result of the last action in plain words, e.g.
	// "settings_opened" or "set"; empty for a plain read.
	Outcome string `json:"outcome"`
}
