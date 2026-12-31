package objects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

// OpenVerified opens the stored object without retaining its bytes and verifies
// its digest before returning the positioned file. The caller must close it.
func (s Store) OpenVerified(ctx context.Context, ref Ref) (*os.File, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	path, err := s.Path(ref)
	if err != nil {
		return nil, err
	}
	// Refuse symlinks in the store tree, including the leaf.
	for p := path; ; p = filepath.Dir(p) {
		info, e := os.Lstat(p)
		if e != nil {
			return nil, failure("read", CodeIO, e)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, failure("read", CodeCorrupt, nil)
		}
		if p == filepath.Clean(s.Root) {
			break
		}
		if filepath.Dir(p) == p {
			return nil, failure("read", CodeInvalid, nil)
		}
	}
	before, err := os.Lstat(path)
	if err != nil {
		return nil, failure("read", CodeIO, err)
	}
	if !before.Mode().IsRegular() {
		return nil, failure("read", CodeCorrupt, nil)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, failure("read", CodeIO, err)
	}
	fail := func(e error) (*os.File, error) { f.Close(); return nil, e }
	opened, err := f.Stat()
	if err != nil {
		return fail(failure("read", CodeIO, err))
	}
	if !os.SameFile(before, opened) {
		return fail(failure("read", CodeCorrupt, nil))
	}
	if _, err = readVerified(ctx, f, ref, false, s.maxSize()); err != nil {
		return fail(err)
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(opened, after) || !after.Mode().IsRegular() || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) {
		return fail(failure("read", CodeCorrupt, err))
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return fail(failure("read", CodeIO, err))
	}
	return f, nil
}
