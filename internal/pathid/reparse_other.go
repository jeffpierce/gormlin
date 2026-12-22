//go:build !windows

package pathid

import "os"

func isReparsePoint(os.FileInfo) bool { return false }
