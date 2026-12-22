package fs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

// rejectSameFile refuses a destination entry that is the source by another name.
func rejectSameFile(source os.FileInfo, folder *mutationFolder, name string) error {
	dst, err := folder.stat(name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if os.SameFile(source, dst) {
		return fmt.Errorf("source and destination refer to the same file (including link aliases)")
	}
	return nil
}

type copiedIdentity struct {
	info os.FileInfo
	hash string
}

func (s *copiedIdentity) check(open func() (*os.File, error)) error {
	f, err := open()
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(s.info, info) || s.info.ModTime() != info.ModTime() || s.info.Size() != info.Size() {
		return fmt.Errorf("source identity or metadata changed during copy")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != s.hash {
		return fmt.Errorf("source bytes changed during copy")
	}
	return nil
}

// Copy to a sibling stage first. No destination is ever opened with O_TRUNC.
func copyFile(ctx context.Context, source, destination string, overwrite bool) (*copiedIdentity, error) {
	in, err := OpenRead(ctx, "move", source)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("copy requires a regular source file")
	}
	// Copy overwrite follows destination symlinks just as content writes do.
	if overwrite {
		destination, err = contentTarget(destination)
		if err != nil {
			return nil, err
		}
	}
	folder, name, err := openFolder(ctx, "move", destination, false)
	if err != nil {
		return nil, err
	}
	defer folder.close()
	if err := rejectSameFile(info, folder, name); err != nil {
		return nil, err
	}
	var destinationInfo os.FileInfo
	if overwrite {
		destinationInfo, err = folder.stat(name)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	mutationStep("checked")
	mode := os.FileMode(0644)
	if destinationInfo != nil {
		mode = destinationInfo.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	}
	out, stage, err := folder.createStage(mode)
	if err != nil {
		return nil, err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			folder.removeStage(stage)
		}
	}()
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, hash), in)
	if err == nil {
		err = out.Chmod(mode)
	}
	if err == nil && destinationInfo != nil {
		err = folder.preserveMetadata(name, stage, out, destinationInfo)
	}
	if err == nil {
		err = out.Sync()
	}
	var written os.FileInfo
	if err == nil {
		written, err = out.Stat()
	}
	closeErr := out.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	mutationStep("staged")
	copied := &copiedIdentity{info: info, hash: hex.EncodeToString(hash.Sum(nil))}
	if err := copied.check(func() (*os.File, error) { return OpenRead(ctx, "move", source) }); err != nil {
		return nil, err
	}
	if err := rejectSameFile(info, folder, name); err != nil {
		return nil, err
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if overwrite {
		// An overwrite destination was resolved by contentTarget above; the
		// resolved path must still resolve to itself before the stage replaces it.
		if err := recheckContentTarget(destination); err != nil {
			return nil, err
		}
	}
	mutationStep("rechecked")
	if err := folder.publish(stage, name, overwrite && destinationInfo != nil, written); err != nil {
		var uncertain *publicationUncertain
		keepStage = errors.As(err, &uncertain)
		return nil, err
	}
	return copied, nil
}
