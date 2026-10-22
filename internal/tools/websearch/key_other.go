//go:build !windows

package websearch

import "os"

func hostBraveKey() string { return os.Getenv("BRAVE_API_KEY") }
