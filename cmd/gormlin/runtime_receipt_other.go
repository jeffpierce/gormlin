//go:build !windows

package main

import "syscall"

// processCPUSeconds is the kernel plus user processor time of the whole
// process, every thread included (Go, CEF and cgo).
func processCPUSeconds() (float64, bool) {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0, false
	}
	return float64(usage.Utime.Nano()+usage.Stime.Nano()) / 1e9, true
}
