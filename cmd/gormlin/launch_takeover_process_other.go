//go:build !windows

package main

import (
	"errors"
	"strings"
)

// Ending the owner is only offered where the native confirm dialog exists
// (Windows); elsewhere the person is told which process to end by hand.
func ownerProcessImage(uint32) (string, bool) { return "", false }

func endOwnerProcess(uint32) error {
	return errors.New("ending the running Gormlin is not offered on this platform")
}

func looksLikeGormlin(image string) bool { return strings.Contains(strings.ToLower(image), "gormlin") }
