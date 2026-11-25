//go:build linux

package cef

/*
unsigned long long shim_signals_onstack_added(void);
*/
import "C"

import "golang.org/x/sys/unix"

// onstackAddedSignals names the signals whose CEF-installed handler lacked
// SA_ONSTACK and got it after cef_initialize (shim_signal.h explains why a
// handler without it corrupts goroutine stacks). Empty means CEF installed
// none, or all already had the flag.
func onstackAddedSignals() []string {
	mask := uint64(C.shim_signals_onstack_added())
	var names []string
	for sig := 1; sig < 65; sig++ {
		if mask&(1<<(sig-1)) != 0 {
			name := unix.SignalName(unix.Signal(sig))
			if name == "" {
				name = unix.Signal(sig).String()
			}
			names = append(names, name)
		}
	}
	return names
}
