package objects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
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
