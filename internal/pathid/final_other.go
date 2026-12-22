//go:build !linux && !darwin && !windows

package pathid

import "os"

func finalPath(*os.File) (string, error) { return "", ErrUnsupported }
