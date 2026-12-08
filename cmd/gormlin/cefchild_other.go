//go:build !darwin

package main

import "os"

// Windows and Linux CEF children are this executable re-run with --type=.
func isCEFChildProcess() bool { return hasCEFTypeSwitch(os.Args[1:]) }
