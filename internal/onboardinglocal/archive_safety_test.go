//go:build linux

package onboardinglocal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUserScopedLinuxArchivePreservesContainedSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows symlink creation requires developer mode or elevated privileges")
	}
	archive := makeLinuxArchive(t, []archiveEntry{
		{name: "bin/ollama", body: "binary", mode: 0755},
		{name: "lib/ollama", dir: true},
		{name: "lib/ollama/libggml-base.so.0.0.0", body: "runtime", mode: 0644},
		{name: "lib/ollama/libggml-base.so.0", link: "libggml-base.so.0.0.0"},
		{name: "lib/ollama/libggml-base.so", link: "libggml-base.so.0"},
	})
	destination := t.TempDir()
	if err := extractLinuxOllamaArchive(context.Background(), archive, destination); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(destination, "lib", "ollama", "libggml-base.so")
	info, err := os.Lstat(alias)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("library alias was not preserved: %v", err)
	}
	got, err := os.ReadFile(alias)
	if err != nil || string(got) != "runtime" {
		t.Fatalf("symlink target read = %q, %v", got, err)
	}
}

func TestUserScopedLinuxArchiveRejectsSymlinkParentTraversal(t *testing.T) {
	archive := makeLinuxArchive(t, []archiveEntry{
		{name: "bin/ollama", body: "binary", mode: 0755},
		{name: "lib/ollama", dir: true},
		{name: "lib/ollama/inside", link: "."},
		{name: "lib/ollama/inside/payload", body: "must not be written", mode: 0644},
	})
	err := extractLinuxOllamaArchive(context.Background(), archive, t.TempDir())
	var typed *Error
	if !errors.As(err, &typed) || typed.Cause != "installer_archive_invalid" {
		t.Fatalf("archive error = %v", err)
	}
}
