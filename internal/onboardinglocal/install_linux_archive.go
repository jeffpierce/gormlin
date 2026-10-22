package onboardinglocal

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

const maxZstdWindow = 1 << 30

var errArchivePathUnsafe = errors.New("archive path crosses a non-directory")

type archiveLink struct{ name, target string }

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func extractLinuxOllamaArchive(ctx context.Context, archive, destination string) error {
	file, err := os.Open(archive)
	if err != nil {
		return &Error{Cause: "installer_archive_unavailable"}
	}
	defer file.Close()
	decoder, err := zstd.NewReader(file, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxMemory(maxZstdWindow))
	if err != nil {
		return &Error{Cause: "installer_archive_invalid"}
	}
	defer decoder.Close()
	return extractLinuxOllamaTarReader(ctx, contextReader{ctx: ctx, r: decoder}, destination)
}

// extractLinuxOllamaTar remains useful for deterministic local archive fixtures.
func extractLinuxOllamaTar(archive, destination string) error {
	file, err := os.Open(archive)
	if err != nil {
		return &Error{Cause: "installer_archive_unavailable"}
	}
	defer file.Close()
	return extractLinuxOllamaTarReader(context.Background(), file, destination)
}

func extractLinuxOllamaTarReader(ctx context.Context, source io.Reader, destination string) error {
	root, err := filepath.Abs(destination)
	if err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	reader := tar.NewReader(contextReader{ctx: ctx, r: source})
	seen := map[string]bool{}
	var links, hardLinks []archiveLink
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return archiveReadError(ctx)
		}
		name, ok := normalizedArchiveName(header.Name)
		if !ok || !allowedLinuxArchiveName(name) || seen[name] {
			return &Error{Cause: "installer_archive_invalid"}
		}
		seen[name] = true
		target := filepath.Join(root, filepath.FromSlash(name))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := makeArchiveDirs(root, name); err != nil {
				return archivePathFailure(err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := makeArchiveDirs(root, path.Dir(name)); err != nil {
				return archivePathFailure(err)
			}
			mode := os.FileMode(header.Mode) & 0755
			if name == "bin/ollama" {
				mode |= 0100
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return &Error{Cause: "install_staging_failed"}
			}
			_, copyErr := io.CopyN(out, reader, header.Size)
			closeErr := out.Close()
			if copyErr != nil || closeErr != nil {
				return archiveReadError(ctx)
			}
		case tar.TypeSymlink:
			if !runtimeLibraryPath(name) || !linkResolvesWithinRuntime(name, header.Linkname) {
				return &Error{Cause: "installer_archive_invalid"}
			}
			if err := makeArchiveDirs(root, path.Dir(name)); err != nil {
				return archivePathFailure(err)
			}
			if err := os.Symlink(header.Linkname, target); err != nil {
				return &Error{Cause: "install_staging_failed"}
			}
			links = append(links, archiveLink{name: name, target: header.Linkname})
		case tar.TypeLink:
			linkName, valid := normalizedArchiveName(header.Linkname)
			if !runtimeLibraryPath(name) || !valid || !runtimeLibraryPath(linkName) {
				return &Error{Cause: "installer_archive_invalid"}
			}
			hardLinks = append(hardLinks, archiveLink{name: name, target: linkName})
		default:
			return &Error{Cause: "installer_archive_invalid"}
		}
	}
	for _, link := range hardLinks {
		source := filepath.Join(root, filepath.FromSlash(link.target))
		info, err := os.Lstat(source)
		if err != nil || !info.Mode().IsRegular() {
			return &Error{Cause: "installer_archive_invalid"}
		}
		destination := filepath.Join(root, filepath.FromSlash(link.name))
		if err := makeArchiveDirs(root, path.Dir(link.name)); err != nil {
			return archivePathFailure(err)
		}
		if err := os.Link(source, destination); err != nil {
			return &Error{Cause: "install_staging_failed"}
		}
	}
	for _, link := range links {
		resolved, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(link.name)))
		if err != nil || !withinDirectory(filepath.Join(root, "lib", "ollama"), resolved) {
			return &Error{Cause: "installer_archive_invalid"}
		}
	}
	if !seen["bin/ollama"] {
		return &Error{Cause: "installer_contents_unavailable"}
	}
	binary, err := os.Lstat(filepath.Join(root, "bin", "ollama"))
	if err != nil || !binary.Mode().IsRegular() {
		return &Error{Cause: "installer_contents_unavailable"}
	}
	library, err := os.Lstat(filepath.Join(root, "lib", "ollama"))
	if err != nil || !library.IsDir() || library.Mode()&os.ModeSymlink != 0 {
		return &Error{Cause: "installer_contents_unavailable"}
	}
	return nil
}

func archiveReadError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return &Error{Cause: "installer_archive_invalid"}
}

func archivePathFailure(err error) error {
	if errors.Is(err, errArchivePathUnsafe) {
		return &Error{Cause: "installer_archive_invalid"}
	}
	return &Error{Cause: "install_staging_failed"}
}

func normalizedArchiveName(value string) (string, bool) {
	if value == "" || strings.Contains(value, "\\") {
		return "", false
	}
	value = strings.TrimPrefix(value, "./")
	for _, part := range strings.Split(value, "/") {
		if part == ".." {
			return "", false
		}
	}
	clean := path.Clean(value)
	return clean, clean != "." && clean != ".." && !strings.HasPrefix(clean, "../") && !path.IsAbs(clean)
}

func allowedLinuxArchiveName(name string) bool {
	return name == "bin" || name == "bin/ollama" || name == "lib" || name == "lib/ollama" || runtimeLibraryPath(name)
}

func runtimeLibraryPath(name string) bool {
	return strings.HasPrefix(name, "lib/ollama/")
}

func linkResolvesWithinRuntime(name, target string) bool {
	if target == "" || strings.Contains(target, "\\") || path.IsAbs(target) {
		return false
	}
	resolved := path.Clean(path.Join(path.Dir(name), target))
	return resolved == "lib/ollama" || runtimeLibraryPath(resolved)
}

func makeArchiveDirs(root, relative string) error {
	if relative == "." || relative == "" {
		return nil
	}
	current := root
	for _, part := range strings.Split(relative, "/") {
		current = filepath.Join(current, part)
		if err := os.Mkdir(current, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errArchivePathUnsafe
		}
	}
	return nil
}

func withinDirectory(root, target string) bool {
	relative, err := filepath.Rel(root, target)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}
