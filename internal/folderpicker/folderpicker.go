// Package folderpicker provides the bounded native directory chooser used by
// onboarding. It only returns an existing directory; it never creates or
// changes filesystem state.
package folderpicker

import (
	"errors"
	"os"
	"path/filepath"
	"unicode/utf16"
)

var (
	ErrUnavailable  = errors.New("folder picker is unavailable on this platform")
	ErrInvalidOwner = errors.New("folder picker requires a Gormlin window owner")
)

const maxPathUTF16 = 32767

func validateInitial(path string) bool {
	if path == "" || !filepath.IsAbs(path) || !boundedPath(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func validateSelection(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || !boundedPath(path) {
		return "", errors.New("folder picker returned an invalid directory path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("folder picker returned a non-directory path")
	}
	return path, nil
}

func boundedPath(path string) bool {
	return len(utf16.Encode([]rune(path))) <= maxPathUTF16
}
