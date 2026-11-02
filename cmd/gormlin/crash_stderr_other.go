//go:build !windows

package main

import "os"

// redirectRuntimeStderr is Windows-only: elsewhere SetCrashOutput sees every
// fatal print.
func redirectRuntimeStderr(*os.File) (bool, error) { return false, nil }
