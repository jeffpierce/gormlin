//go:build windows && ceftrustedinput

package cef

/*
#include "shim.h"
extern void shim_private_context_stop(void);
*/
import "C"

// DiscardPrivateSessionForWitness simulates a lost private session while an
// opener still exists. The retained browser must refuse new popups.
func (h *Host) DiscardPrivateSessionForWitness() error {
	return h.Do(func() error {
		C.shim_private_context_stop()
		return nil
	})
}
