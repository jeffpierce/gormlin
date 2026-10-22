//go:build !windows

package computeruse

import "os"

func secureWorkerDirectory(path string) error { return os.Chmod(path, 0700) }
func secureWorkerFile(path string) error      { return os.Chmod(path, 0600) }
