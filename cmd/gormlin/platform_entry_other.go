//go:build !darwin && !linux

package main

import "io"

func lockCEFMainThread() {}

func runOnPlatform(args []string, stdout, stderr io.Writer, gate Gate, gateErr error) int {
	return run(args, stdout, stderr, gate, gateErr)
}
