//go:build !windows

package oslocation

import "errors"

// OpenSettings has no page to open here: Check never reports Settings on
// this system, so no button offers it.
func OpenSettings() error {
	return errors.New("oslocation: this system has no location settings page Gormlin can open")
}
