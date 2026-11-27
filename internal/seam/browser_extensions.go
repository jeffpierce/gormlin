package seam

import "context"

// BrowserExtension is one installed browser extension as Chrome's extension
// system reports it. Chrome's profile is the one record of what is installed
// and whether it is enabled; Gormlin keeps no list of its own.
// BrowserExtensionState is Chrome's word for what an extension is doing.
type BrowserExtensionState string

const (
	BrowserExtensionEnabled     BrowserExtensionState = "enabled"
	BrowserExtensionDisabled    BrowserExtensionState = "disabled"
	BrowserExtensionTerminated  BrowserExtensionState = "terminated"
	BrowserExtensionBlocklisted BrowserExtensionState = "blocklisted"
)

type BrowserExtension struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	// State is Chrome's word for the extension.
	State BrowserExtensionState `json:"state"`
	// IconDataURL is the extension's declared icon as a data: URL, or "" when
	// its manifest declares none.
	IconDataURL string `json:"icon_data_url"`
	// HasOptions is true when the manifest declares an options page.
	HasOptions bool `json:"has_options"`
	// HasPopup is true when the enabled extension declares a default action page.
	HasPopup bool `json:"has_popup"`
	// Managed is true when Gormlin installed it from a folder and owns the copy
	// under the data root's extensions folder.
	Managed bool `json:"managed"`
	// LoadError is Chrome's own text when the extension failed to load.
	LoadError string `json:"load_error,omitempty"`
}

// BrowserExtensionAuthority installs, lists, enables, disables and removes
// extensions while Gormlin runs; no operation needs a restart.
type BrowserExtensionAuthority interface {
	ListExtensions(context.Context) ([]BrowserExtension, error)
	// InstallExtensionFolder copies the unpacked extension at folder into the
	// data root and loads the copy.
	InstallExtensionFolder(ctx context.Context, folder string) (BrowserExtension, error)
	SetExtensionEnabled(ctx context.Context, id string, enabled bool) (BrowserExtension, error)
	// RemoveExtension asks Chrome to uninstall it and then deletes any managed copy.
	// Dismissing Chrome's confirmation returns cancelled without an error.
	RemoveExtension(ctx context.Context, id string) (cancelled bool, err error)
	// OpenExtensionOptions opens the extension's options page in a browser tab.
	OpenExtensionOptions(ctx context.Context, id string) error
	OpenExtensionPopup(ctx context.Context, id string) error
	// SubscribeExtensions calls notify with the full list after every change
	// Chrome reports, from any source, until cancel is called.
	SubscribeExtensions(notify func([]BrowserExtension)) (cancel func())
}

// CodeBrowserExtensionRefused identifies invalid extension input or an
// operation Chrome declined, such as an uninstall blocked by policy.
const CodeBrowserExtensionRefused Code = "ERR-BROWSER-EXTENSION-REFUSED"
