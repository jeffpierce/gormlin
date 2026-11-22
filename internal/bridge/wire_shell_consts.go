package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// Constants of the wire types that live in seam (see seam/wire_browser_shell.go).
const (
	ClipboardCopyImage           = seam.ClipboardCopyImage
	ClipboardCopyText            = seam.ClipboardCopyText
	ClipboardOutcomeOK           = seam.ClipboardOutcomeOK
	ClipboardOutcomeFailed       = seam.ClipboardOutcomeFailed
	ClipboardCauseNotAllowed     = seam.ClipboardCauseNotAllowed
	ClipboardCauseSecurity       = seam.ClipboardCauseSecurity
	ClipboardCauseData           = seam.ClipboardCauseData
	ClipboardCauseType           = seam.ClipboardCauseType
	ClipboardCauseInvalidState   = seam.ClipboardCauseInvalidState
	ClipboardCauseAbort          = seam.ClipboardCauseAbort
	ClipboardCauseTimeout        = seam.ClipboardCauseTimeout
	ClipboardCauseUnknown        = seam.ClipboardCauseUnknown
	ClipboardCauseClipboard      = seam.ClipboardCauseClipboard
	ClipboardCauseAPIUnavailable = seam.ClipboardCauseAPIUnavailable
	ClipboardCauseWriteFailed    = seam.ClipboardCauseWriteFailed
	ShellZoomObserve             = seam.ShellZoomObserve
	ShellZoomIn                  = seam.ShellZoomIn
	ShellZoomOut                 = seam.ShellZoomOut
	ShellZoomReset               = seam.ShellZoomReset
	ShellZoomRestore             = seam.ShellZoomRestore
	ShellZoomObserved            = seam.ShellZoomObserved
	ShellZoomApplied             = seam.ShellZoomApplied
	BrowserExtensionsList        = seam.BrowserExtensionsList
	BrowserExtensionsPickFolder  = seam.BrowserExtensionsPickFolder
	BrowserExtensionsInstall     = seam.BrowserExtensionsInstall
	BrowserExtensionsSetEnabled  = seam.BrowserExtensionsSetEnabled
	BrowserExtensionsRemove      = seam.BrowserExtensionsRemove
	BrowserExtensionsOpenOptions = seam.BrowserExtensionsOpenOptions
	BrowserExtensionsOpenPopup   = seam.BrowserExtensionsOpenPopup
)
