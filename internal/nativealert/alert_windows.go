//go:build windows

package nativealert

import "golang.org/x/sys/windows"

func showNative(alert Alert) error {
	title, err := windows.UTF16PtrFromString(alert.Title)
	if err != nil {
		return ErrDisplay
	}
	body, err := windows.UTF16PtrFromString(alert.Body)
	if err != nil {
		return ErrDisplay
	}
	_, err = windows.MessageBox(0, body, title,
		windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	if err != nil {
		return ErrDisplay
	}
	return nil
}
