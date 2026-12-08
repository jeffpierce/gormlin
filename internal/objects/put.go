package objects

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func (s Store) Put(ctx context.Context, data []byte, mediaType string) (Ref, error) {
	return s.PutChecked(ctx, data, mediaType, nil)
}

// PutChecked stages the bytes and runs check before committing the object name.
// A refused check returns its error unchanged, publishes nothing and never
// removes an existing object with the same digest. A deduplicated read still
// runs check before returning the shared object's reference.
func (s Store) PutChecked(ctx context.Context, data []byte, mediaType string, check func() error) (ref Ref, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err = checkContext(ctx, "put"); err != nil {
		return Ref{}, err
	}
	if int64(len(data)) > s.maxSize() {
		return Ref{}, failure("put", CodeTooLarge, nil)
	}
	if !validMediaType(mediaType) {
		return Ref{}, failure("put", CodeInvalid, nil)
	}
	digest := sha256.Sum256(data)
	ref = Ref{Digest: hex.EncodeToString(digest[:]), MediaType: mediaType, Size: int64(len(data))}
	path, err := s.Path(ref)
	if err != nil {
		return Ref{}, err
	}
	if _, err = readPath(ctx, path, ref, false, s.maxSize()); err == nil {
		if check != nil {
			if err = check(); err != nil {
				return Ref{}, err
			}
		}
		return ref, nil
	} else {
		var objectErr *Error
		if !errors.As(err, &objectErr) || objectErr.Code != CodeMissing {
			return Ref{}, err
		}
	}
	if err = checkContext(ctx, "put"); err != nil {
		return Ref{}, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return Ref{}, failure("put", CodeIO, err)
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return Ref{}, failure("put", CodeIO, err)
	}
	tempPath := temp.Name()
	defer func() {
		_ = temp.Close()
		cleanupErr := os.Remove(tempPath)
		if cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
			if err == nil {
				ref, err = Ref{}, failure("cleanup", CodeIO, cleanupErr)
			} else if check != nil {
				// Checked callers may have refused publication for privacy;
				// preserve that reason and report a failed staging cleanup.
				err = errors.Join(err, failure("cleanup", CodeIO, cleanupErr))
			}
		}
	}()
	if err = writePrepared(ctx, temp, data, ref); err != nil {
		return Ref{}, err
	}
	if err = temp.Close(); err != nil {
		return Ref{}, failure("put", CodeIO, err)
	}
	if err = checkContext(ctx, "publish"); err != nil {
		return Ref{}, err
	}
	if check != nil {
		if err = check(); err != nil {
			return Ref{}, err
		}
	}
	// Hard-link publication is atomic and cannot replace an existing name on
	// Windows or Unix. Both names are on the same filesystem. Unsupported
	// filesystems fail explicitly; there is no clobbering rename fallback.
	if err = os.Link(tempPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			if _, err = readPath(ctx, path, ref, false, s.maxSize()); err == nil {
				return ref, nil
			}
			return Ref{}, err
		}
		return Ref{}, failure("publish", CodeIO, err)
	}
	if err = checkContext(ctx, "publish"); err != nil {
		// The immutable object may exist, but no successful reference is returned.
		// Only this call's temporary alias is cleaned; canonical objects stay.
		return Ref{}, err
	}
	return ref, nil
}

// PutReader stores a bounded stream without retaining it in memory. A caller
// may use it for large user artifacts while ordinary Put stays byte-oriented.
func (s Store) PutReader(ctx context.Context, input io.Reader, mediaType string) (Ref, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !validMediaType(mediaType) {
		return Ref{}, failure("put", CodeInvalid, nil)
	}
	if err := checkContext(ctx, "put"); err != nil {
		return Ref{}, err
	}
	if s.maxSize() <= 0 {
		return Ref{}, failure("put", CodeInvalid, nil)
	}
	if s.Root == "" || !filepath.IsAbs(s.Root) {
		return Ref{}, failure("path", CodeInvalid, nil)
	}
	// Stage once while hashing, then publish the staged file at its digest path.
	tmpDir := filepath.Join(s.Root, ".staging")
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		return Ref{}, failure("put", CodeIO, err)
	}
	f, err := os.CreateTemp(tmpDir, ".pending-")
	if err != nil {
		return Ref{}, failure("put", CodeIO, err)
	}
	name := f.Name()
	defer os.Remove(name)
	h := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(f, h), &contextReader{ctx: ctx, reader: io.LimitReader(input, s.maxSize()+1)}, make([]byte, 64<<10))
	if err != nil {
		_ = f.Close()
		return Ref{}, failure("put", CodeIO, err)
	}
	if n > s.maxSize() {
		_ = f.Close()
		return Ref{}, failure("put", CodeTooLarge, nil)
	}
	if err = f.Sync(); err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		return Ref{}, failure("put", CodeIO, err)
	}
	ref := Ref{Digest: hex.EncodeToString(h.Sum(nil)), MediaType: mediaType, Size: n}
	path, err := s.Path(ref)
	if err != nil {
		return Ref{}, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return Ref{}, failure("put", CodeIO, err)
	}
	if err = os.Link(name, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			if _, readErr := readPath(ctx, path, ref, false, s.maxSize()); readErr == nil {
				return ref, nil
			} else {
				return Ref{}, readErr
			}
		}
		return Ref{}, failure("publish", CodeIO, err)
	}
	return ref, nil
}

func writePrepared(ctx context.Context, file *os.File, data []byte, ref Ref) error {
	for len(data) > 0 {
		if err := checkContext(ctx, "put"); err != nil {
			return err
		}
		chunk := min(len(data), 64<<10)
		n, err := file.Write(data[:chunk])
		if err != nil {
			return failure("put", CodeIO, err)
		}
		if n != chunk {
			return failure("put", CodeIO, io.ErrShortWrite)
		}
		data = data[n:]
	}
	if err := file.Sync(); err != nil {
		return failure("sync", CodeIO, err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return failure("verify", CodeIO, err)
	}
	_, err := readVerified(ctx, file, ref, false, MaxSize)
	return err
}
