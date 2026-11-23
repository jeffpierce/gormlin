//go:build windows

package nativealert

import "golang.org/x/sys/windows"

// idYes is MessageBox's IDYES result.
const idYes = 6

func confirmNative(alert Alert) (bool, error) {
	title, err := windows.UTF16PtrFromString(alert.Title)
	if err != nil {
		return false, ErrDisplay
	}
	body, err := windows.UTF16PtrFromString(alert.Body)
	if err != nil {
		return false, ErrDisplay
	}
	choice, err := windows.MessageBox(0, body, title,
		windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	if err != nil {
		return false, ErrDisplay
	}
	return choice == idYes, nil
}
