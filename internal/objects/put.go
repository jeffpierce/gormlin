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

func (s Store) Put(ctx context.Context, data []byte, mediaType string) (ref Ref, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err = checkContext(ctx, "put"); err != nil {
		return Ref{}, err
	}
	if int64(len(data)) > MaxSize {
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
	if _, err = readPath(ctx, path, ref, false); err == nil {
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
		if cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) && err == nil {
			ref, err = Ref{}, failure("cleanup", CodeIO, cleanupErr)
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
	// Hard-link publication is atomic and cannot replace an existing name on
	// Windows or Unix. Both names are on the same filesystem. Unsupported
	// filesystems fail explicitly; there is no clobbering rename fallback.
	if err = os.Link(tempPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			if _, err = readPath(ctx, path, ref, false); err == nil {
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
	_, err := readVerified(ctx, file, ref, false)
	return err
}
