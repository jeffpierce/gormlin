package onboardinglocal

import (
	"archive/tar"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestLinuxInstallerOfferDoesNotRequireSystemZstd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	observed := (linuxInstaller{}).observe(context.Background(), nil, nil)
	if observed.platform != "linux" || observed.state != "missing" || !observed.available || observed.cause != "" {
		t.Fatalf("installer offer = %+v", observed)
	}
}

func TestLinuxUserArchiveExtractsOnlyOllamaRuntime(t *testing.T) {
	archive := makeLinuxArchive(t, []archiveEntry{
		{name: "bin/ollama", body: "binary", mode: 0755},
		{name: "lib/ollama", dir: true},
		{name: "lib/ollama/libggml.so", body: "runtime", mode: 0644},
	})
	destination := t.TempDir()
	if err := extractLinuxOllamaArchive(context.Background(), archive, destination); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"bin/ollama": "binary", "lib/ollama/libggml.so": "runtime"} {
		got, err := os.ReadFile(filepath.Join(destination, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Fatalf("extracted %s = %q, %v", name, got, err)
		}
	}
	if mode, err := os.Stat(filepath.Join(destination, "bin", "ollama")); err != nil || mode.Mode().Perm()&0100 == 0 {
		t.Fatalf("runtime binary is not executable: %v, %v", mode, err)
	}
}

func TestLinuxUserArchiveAllowsImplicitRuntimeDirectory(t *testing.T) {
	archive := makeLinuxArchive(t, []archiveEntry{
		{name: "bin/ollama", body: "binary", mode: 0755},
		{name: "lib/ollama/libggml.so", body: "runtime", mode: 0644},
	})
	destination := t.TempDir()
	if err := extractLinuxOllamaArchive(context.Background(), archive, destination); err != nil {
		t.Fatal(err)
	}
	library, err := os.Lstat(filepath.Join(destination, "lib", "ollama"))
	if err != nil || !library.IsDir() || library.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("runtime directory is not a physical directory: %v, %v", library, err)
	}
	got, err := os.ReadFile(filepath.Join(destination, "lib", "ollama", "libggml.so"))
	if err != nil || string(got) != "runtime" {
		t.Fatalf("runtime library = %q, %v", got, err)
	}
}
func TestLinuxUserArchiveRejectsTraversalAndLinks(t *testing.T) {
	for _, entry := range []archiveEntry{
		{name: "../../outside", body: "bad", mode: 0644},
		{name: "lib/ollama/link", link: "../../outside"},
	} {
		t.Run(entry.name, func(t *testing.T) {
			archive := makeLinuxArchive(t, []archiveEntry{{name: "bin/ollama", body: "binary", mode: 0755}, {name: "lib/ollama", dir: true}, entry})
			if err := extractLinuxOllamaArchive(context.Background(), archive, t.TempDir()); err == nil {
				t.Fatal("expected unsafe archive rejection")
			} else {
				var typed *Error
				if !errors.As(err, &typed) || typed.Cause != "installer_archive_invalid" {
					t.Fatalf("archive error = %v", err)
				}
			}
		})
	}
}

type archiveEntry struct {
	name, body, link string
	mode             int64
	dir              bool
}

func makeLinuxArchive(t *testing.T, entries []archiveEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture.tar.zst")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := zstd.NewWriter(file)
	if err != nil {
		t.Fatal(err)
	}
	writer := tar.NewWriter(encoder)
	for _, entry := range entries {
		typeFlag := byte(tar.TypeReg)
		size := int64(len(entry.body))
		if entry.dir {
			typeFlag, size = tar.TypeDir, 0
		}
		if entry.link != "" {
			typeFlag, size = tar.TypeSymlink, 0
		}
		header := &tar.Header{Name: entry.name, Typeflag: typeFlag, Mode: entry.mode, Size: size, Linkname: entry.link}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if entry.body != "" {
			if _, err := writer.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
