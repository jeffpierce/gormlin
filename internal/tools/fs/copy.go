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

// check reads the open file f from its start and compares it with the copy.
func (s *copiedIdentity) check(f *os.File) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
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

// copyFile copies the source, open as in, to the entry name of folder, through a
// stage beside it. No destination is ever opened with O_TRUNC. At the Project
// tier both are held open since they were checked, and nothing is looked up by
// its path.
func copyFile(ctx context.Context, source *moveSource, in *os.File, folder *mutationFolder, name string, overwrite bool) (*copiedIdentity, error) {
	info, err := in.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("copy requires a regular source file")
	}
	// Copy overwrite follows destination symlinks just as content writes do. At
	// the Project tier Move did so before it opened the folder.
	if overwrite && !folder.held() {
		destination, err := contentTarget(folder.entry(name))
		if err != nil {
			return nil, err
		}
		if folder, name, err = openFolder(ctx, "move", destination); err != nil {
			return nil, err
		}
	}
	if err := rejectSameFile(info, folder, name); err != nil {
		return nil, err
	}
	var destinationInfo os.FileInfo
	existing := false
	if overwrite {
		if folder.held() {
			destinationInfo, err = folder.lstat(name)
		} else {
			destinationInfo, err = folder.stat(name)
		}
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if existing = err == nil; existing && !destinationInfo.Mode().IsRegular() {
			destinationInfo = nil // a link is replaced, as a rename replaces it, and has nothing to keep
		}
	}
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
	if err := source.recheck(in, copied); err != nil {
		return nil, err
	}
	if err := rejectSameFile(info, folder, name); err != nil {
		return nil, err
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if overwrite {
		// The destination was resolved above or by Move; its folder must still be
		// at that path before the stage replaces it.
		if err := folder.recheckTarget(name); err != nil {
			return nil, err
		}
	}
	mutationStep("rechecked")
	if err := folder.publish(stage, name, existing, written); err != nil {
		var uncertain *publicationUncertain
		keepStage = errors.As(err, &uncertain)
		return nil, err
	}
	return copied, nil
}
