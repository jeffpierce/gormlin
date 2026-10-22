package shell

// FocusSnapshot is a read-only classification of native keyboard focus.
// UI diagnostics use the enum fields; raw handles preserve the existing native receipt.
type FocusSnapshot struct {
	Readback            string
	Foreground          string
	FocusedWindow       string
	ContentFocused      string
	ShellViewFocused    string
	ShellBrowserFocused bool
	CEFWindowHWND       string
	ShellBrowserHWND    string
	ContentHWND         string
	FocusedHWND         string
}
