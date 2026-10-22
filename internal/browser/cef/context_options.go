//go:build windows || darwin || linux

package cef

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Keep the Browser profile at its existing absolute path. The shell profile
// is a sibling under the CEF root; nesting it inside Browser would entangle
// the two profile trees even if Chromium kept their cookies apart.
func validateContextOptions(opts *Options) error {
	content := filepath.Clean(opts.CachePath)
	if !filepath.IsAbs(content) {
		return fmt.Errorf("cef: content cache path must be absolute: %q", opts.CachePath)
	}
	if opts.ShellCachePath == "" {
		opts.ShellCachePath = filepath.Join(filepath.Dir(content), "cef-shell")
	}
	shell := filepath.Clean(opts.ShellCachePath)
	if !filepath.IsAbs(shell) ||
		!strings.EqualFold(filepath.Dir(shell), filepath.Dir(content)) ||
		strings.EqualFold(shell, content) {
		return fmt.Errorf("cef: shell cache must be a distinct sibling of content cache")
	}
	opts.CachePath = content
	opts.ShellCachePath = shell
	return nil
}
