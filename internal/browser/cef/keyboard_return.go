//go:build windows || darwin || linux

package cef

// EventKeyboardReturn is SHIM_EV_KEYBOARD_RETURN (shim_window_return.h): where
// the keyboard went when the window was left or came back (Windows and Linux),
// and on Linux when a page's keys went to the application's own controls.
// Event.KeyboardReturn names the decision; no key or page content is carried.
// Handle is the page the decision is about, or the shell.
const EventKeyboardReturn EventKind = 71

// Keyboard decisions, the spelling the receipts carry.
const (
	KeyboardLeftPage        = "left_page"           // window left while this page held the keyboard
	KeyboardLeftShell       = "left_shell"          // window left while no page held it
	KeyboardBackToPage      = "back_to_page"        // window back: the host gives this page the keyboard
	KeyboardBackToShell     = "back_to_shell"       // window back: no page had it; the shell took it
	KeyboardPageGone        = "page_gone"           // window back: that page is hidden or closed; the shell took it
	KeyboardBackByClick     = "back_by_click"       // window back by a click: the click decides
	KeyboardPageKeysToShell = "page_keys_to_shell"  // Linux: keys over this page go to the shell
	KeyboardPageKeysToPage  = "page_keys_to_page"   // Linux: this page holds the keyboard again
	KeyboardPageReleased    = "page_released"       // Linux: the shell asked; this page gave up X focus
	KeyboardPageTook        = "page_took"           // Linux: this page gained focus and took X focus
	KeyboardPageNotTaken    = "page_not_taken"      // Linux: this page gained focus while hidden or outside the window's focus
	KeyboardPageRefused     = "page_refused"        // Linux: this page asked for focus while an agent drives it
	KeyboardPageClickReturn = "page_click_returned" // Linux: an agent's click gave this page X focus; it went back
)

func keyboardReturnDecision(aux int64) string {
	switch aux {
	case 1:
		return KeyboardLeftPage
	case 2:
		return KeyboardLeftShell
	case 3:
		return KeyboardBackToPage
	case 4:
		return KeyboardBackToShell
	case 5:
		return KeyboardPageGone
	case 6:
		return KeyboardBackByClick
	case 7:
		return KeyboardPageKeysToShell
	case 8:
		return KeyboardPageKeysToPage
	case 9:
		return KeyboardPageReleased
	case 10:
		return KeyboardPageTook
	case 11:
		return KeyboardPageNotTaken
	case 12:
		return KeyboardPageRefused
	case 13:
		return KeyboardPageClickReturn
	default:
		return rawCode("keyboard_return", int(aux))
	}
}
