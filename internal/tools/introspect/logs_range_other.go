//go:build !darwin && !linux && !windows

package introspect

import "os"

func logChangeTime(*os.File) int64 { return 0 }
