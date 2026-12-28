//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
extern int shim_profile_reauth_status(char* cause, int cause_len);
extern int shim_profile_download_bubble_status(char* cause, int cause_len);
extern int shim_profile_download_check_status(char* cause, int cause_len);
*/
import "C"

// profileReauth reports whether Chrome accepted the preference that asks the OS
// (Windows Hello, Touch ID) to re-authenticate before filling a saved password,
// with the reason when it did not. Chrome registers it on Windows and macOS only.
func profileReauth() (string, string) {
	var cause [160]C.char
	switch C.shim_profile_reauth_status(&cause[0], C.int(len(cause))) {
	case 1:
		return "required_before_fill", ""
	case 2:
		return "unsupported", C.GoString(&cause[0])
	}
	return "not_applied", "content request context did not finish initializing"
}

// profileDownloadBubble reports whether Chrome accepted turning off its
// download bubble's auto-opening partial view on the content profile
// (shim_profile_prefs.c), with the reason when it did not. Gormlin's Downloads
// panel is the downloads UI; "auto_open_on" means the bubble can still appear.
func profileDownloadBubble() (string, string) {
	var cause [160]C.char
	switch C.shim_profile_download_bubble_status(&cause[0], C.int(len(cause))) {
	case 1:
		return "auto_open_off", ""
	case 2:
		return "auto_open_on", C.GoString(&cause[0])
	}
	return "not_applied", "content request context did not finish initializing"
}

// profileDownloadCheck reports whether Chrome accepted turning off its download
// check on the content profile (shim_profile_prefs.c), with the reason when it
// did not. "on" means Chrome still tells Google which archives and programs are
// downloaded.
func profileDownloadCheck() (string, string) {
	var cause [160]C.char
	switch C.shim_profile_download_check_status(&cause[0], C.int(len(cause))) {
	case 1:
		return "off", ""
	case 2:
		return "on", C.GoString(&cause[0])
	}
	return "not_applied", "content request context did not finish initializing"
}
