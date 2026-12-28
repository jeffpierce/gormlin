//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
extern int shim_secure_pref_status(int index, char* cause, int cause_len);
*/
import "C"

// securePrefNames are the secure profile's preferences in the native order
// (shim_profile_prefs.c), as receipt field names.
var securePrefNames = [...]string{
	"secure_credentials_enable_service", "secure_credentials_enable_autosignin",
	"secure_autofill_profile_enabled", "secure_autofill_credit_card_enabled",
	"secure_download_bubble_partial_view_enabled", "secure_safebrowsing_enabled",
}

// securePrefFields reports each secure-profile preference as "off" when Chrome
// took it, else "rejected" or "not_applied" with a <name>_cause field, and
// whether every one is off.
func securePrefFields() ([]any, bool) {
	fields := make([]any, 0, 4*len(securePrefNames))
	allOff := true
	for i, name := range securePrefNames {
		var cause [160]C.char
		state, why := "not_applied", "secure request context did not finish initializing"
		switch C.shim_secure_pref_status(C.int(i), &cause[0], C.int(len(cause))) {
		case 1:
			state, why = "off", ""
		case 2:
			state, why = "rejected", C.GoString(&cause[0])
		}
		fields = append(fields, name, state)
		if why != "" {
			allOff = false
			fields = append(fields, name+"_cause", why)
		}
	}
	return fields, allOff
}
