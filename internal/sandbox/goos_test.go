//go:build linux || darwin

package sandbox

import "runtime"

func runtimeIsDarwin() bool { return runtime.GOOS == "darwin" }
