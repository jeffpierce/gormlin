//go:build ceftrustedinput && cefuninstallwitness && windows

package cef

import "time"

func extUninstallWitnessSetDialogWait(d time.Duration) func() {
	previous := extUninstallDialogWait
	extUninstallDialogWait = d
	return func() { extUninstallDialogWait = previous }
}
