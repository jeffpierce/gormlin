//go:build !windows

package main

import "time"

// processCreationTime is only measured on Windows, where the pre-main gap was
// seen; elsewhere the timeline starts at main().
func processCreationTime() (time.Time, bool) { return time.Time{}, false }
