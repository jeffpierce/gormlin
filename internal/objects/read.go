package objects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func (s Store) Read(ctx context.Context, ref Ref) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContext(ctx, "read"); err != nil {
		return nil, err
	}
	path, err := s.Path(ref)
	if err != nil {
		return nil, err
	}
	return readPath(ctx, path, ref, true, s.maxSize())
}

func readPath(ctx context.Context, path string, ref Ref, retain bool, maxSize int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		code := CodeIO
		if errors.Is(err, os.ErrNotExist) {
			code = CodeMissing
		}
		return nil, failure("read", code, err)
	}
	if !info.Mode().IsRegular() {
		return nil, failure("read", CodeCorrupt, nil)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, failure("read", CodeIO, err)
	}
	defer file.Close()
	return readVerified(ctx, file, ref, retain, maxSize)
}

// Verify actual bytes, even when a file is already at the correct digest path.
// The limit also covers a file growing between Stat and Read.
func readVerified(ctx context.Context, file *os.File, ref Ref, retain bool, maxSize int64) ([]byte, error) {
	if err := checkContext(ctx, "read"); err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, failure("read", CodeIO, err)
	}
	if info.Size() > maxSize {
		return nil, failure("read", CodeTooLarge, nil)
	}
	if !info.Mode().IsRegular() || info.Size() != ref.Size {
		return nil, failure("read", CodeCorrupt, nil)
	}
	digest := sha256.New()
	var data bytes.Buffer
	var output io.Writer = digest
	if retain {
		output = io.MultiWriter(digest, &data)
	}
	reader := &contextReader{ctx: ctx, reader: io.LimitReader(file, ref.Size+1)}
	n, err := io.CopyBuffer(output, reader, make([]byte, 64<<10))
	if ctxErr := checkContext(ctx, "read"); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, failure("read", CodeIO, err)
	}
	if n != ref.Size || hex.EncodeToString(digest.Sum(nil)) != ref.Digest {
		return nil, failure("read", CodeCorrupt, nil)
	}
	return data.Bytes(), nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// OpenStable verifies an immutable object's digest on first use, reusing that
// verification only for the same file, size and mtime at the digest path.
// Callers must run check after reading, before using the bytes, and close the
// file. This assumes store immutability, not protection from in-place edits
// that also preserve the original modification time.
func (s Store) OpenStable(ctx context.Context, ref Ref) (*os.File, func() error, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContext(ctx, "read"); err != nil {
		return nil, nil, err
	}
	path, err := s.Path(ref)
	if err != nil {
		return nil, nil, err
	}
	inspect := func() (os.FileInfo, error) {
		var leaf os.FileInfo
		for p := path; ; p = filepath.Dir(p) {
			info, e := os.Lstat(p)
			if e != nil {
				code := CodeIO
				if errors.Is(e, os.ErrNotExist) {
					code = CodeMissing
				}
				return nil, failure("read", code, e)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil, failure("read", CodeCorrupt, nil)
			}
			if p == path {
				leaf = info
			}
			if p == filepath.Clean(s.Root) {
				break
			}
			if filepath.Dir(p) == p {
				return nil, failure("read", CodeInvalid, nil)
			}
		}
		if !leaf.Mode().IsRegular() || leaf.Size() != ref.Size {
			return nil, failure("read", CodeCorrupt, nil)
		}
		return leaf, nil
	}
	before, err := inspect()
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		code := CodeIO
		if errors.Is(err, os.ErrNotExist) {
			code = CodeMissing
		}
		return nil, nil, failure("read", code, err)
	}
	opened, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, failure("read", CodeIO, err)
	}
	if !opened.Mode().IsRegular() || opened.Size() != ref.Size || !os.SameFile(before, opened) || !before.ModTime().Equal(opened.ModTime()) {
		f.Close()
		return nil, nil, failure("read", CodeCorrupt, nil)
	}
	check := func() error {
		if err := checkContext(ctx, "read"); err != nil {
			return err
		}
		after, err := inspect()
		if err != nil {
			return err
		}
		current, err := f.Stat()
		if err != nil {
			return failure("read", CodeIO, err)
		}
		if !current.Mode().IsRegular() || current.Size() != ref.Size || !os.SameFile(opened, current) || !os.SameFile(opened, after) || !opened.ModTime().Equal(current.ModTime()) || !opened.ModTime().Equal(after.ModTime()) {
			return failure("read", CodeCorrupt, nil)
		}
		return nil
	}
	if err := stableReads.verify(ctx, path, opened, func() error {
		if err := check(); err != nil {
			return err
		}
		if _, err := readVerified(ctx, f, ref, false, s.maxSize()); err != nil {
			return fmt.Errorf("stable digest verification: %w", err)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return failure("read", CodeIO, err)
		}
		return check()
	}, check); err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, check, nil
}
