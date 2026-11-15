//go:build !linux

package nativeui

import "io"

func WorkerMain(args []string, stdin io.Reader, stdout, stderr io.Writer) (bool, int) {
	if len(args) > 0 && args[0] == "--gormlin-native-picker-worker" {
		return true, 2
	}
	return false, 0
}
