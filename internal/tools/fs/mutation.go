package fs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	it "github.com/jeffpierce/gormlin/internal/tools"
)

// One gate covers all in-process fs mutations, including aliases and recursive
// deletes. It deliberately does NOT claim to lock out external programs.
var mutationGate = make(chan struct{}, 1)

func beginMutation(ctx context.Context, action string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	started := time.Now()
	select {
	case mutationGate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		<-mutationGate
		return nil, err
	}
	slog.DebugContext(ctx, "fs mutation acquired", "module", fsModule, "action", action,
		"operation_id", string(it.ExecutionContextFrom(ctx).OperationID), "wait_ms", time.Since(started).Milliseconds(),
		"scope", "in_process_fs_mutations")
	return func() { <-mutationGate }, nil
}

// testHookMutation runs between a mutation's check and each later step; tests
// swap the folder there.
var testHookMutation func(step string)

func mutationStep(step string) {
	if testHookMutation != nil {
		testHookMutation(step)
	}
}

type fileSnapshot struct {
	info os.FileInfo
	data []byte
}

func snapshotFile(folder *mutationFolder, name string) (*fileSnapshot, error) {
	f, err := folder.open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", folder.entry(name))
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	s := &fileSnapshot{info: info, data: data}
	if err := s.check(folder, name); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *fileSnapshot) check(folder *mutationFolder, name string) error {
	info, err := folder.stat(name)
	if err == nil && os.SameFile(s.info, info) && info.Mode() == s.info.Mode() && info.ModTime() == s.info.ModTime() {
		data, readErr := folder.readAll(name)
		if readErr == nil && bytes.Equal(data, s.data) {
			return nil
		}
		err = readErr
	}
	return newToolError(CodeHashMismatch, fmt.Sprintf("the file %q changed while preparing replacement; re-read before retrying; no replacement was published", folder.entry(name)), err)
}

func (f *mutationFolder) readAll(name string) ([]byte, error) {
	file, err := f.open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

// Resolve existing links for content writes; do not replace a symlink itself.
func contentTarget(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	if _, linkErr := os.Lstat(path); os.IsNotExist(linkErr) {
		return path, nil
	}
	return "", err
}

// flushParent flushes the directory holding path. Tests replace it to reach the
// failure branch, which a healthy filesystem never shows.
var flushParent = syncParent

// recheckContentTarget re-resolves a target that contentTarget already resolved.
// The resolved absolute path is what the rename publishes to, so a symlinked
// ancestor retargeted after resolution would send the write somewhere else.
// Comparing the fresh resolution with the resolved path refuses that redirect.
// A create has no resolvable final name; there both calls return the path
// unchanged, and the write lands in the directory that was resolved to.
func recheckContentTarget(path string) error {
	now, err := contentTarget(path)
	if err == nil && now == path {
		return nil
	}
	return targetMoved(path, err)
}

func targetMoved(path string, err error) error {
	return newToolError(CodeHashMismatch, fmt.Sprintf("the write target %q moved after it was resolved; re-read before retrying; no replacement was published", path), err)
}

// writeTarget is contentTarget; at the Project tier the read boundary follows
// the links, and one it does not let the agent follow is refused. Where path
// rules can decide the call it is the place they decided about.
func writeTarget(ctx context.Context, action, path string) (string, error) {
	boundary := it.ReadBoundaryFrom(ctx)
	var verdict it.ReadVerdict
	switch {
	case boundary != nil:
		verdict = boundary.CheckDecided(path)
	case it.DecidedByRules(ctx, path):
		var err error
		if verdict, err = it.FollowDecided(ctx, path); err != nil {
			return "", err
		}
	default:
		return contentTarget(path)
	}
	if !verdict.Allowed {
		return "", readRefused(ctx, action, verdict)
	}
	return verdict.Path, nil
}

// recheckTarget refuses a replacement whose path leads elsewhere by now. At
// the Project tier it would still land in the open folder; it is refused so
// that the caller is not told of a file that is no longer at its path.
func (f *mutationFolder) recheckTarget(name string) error {
	if !f.held() {
		return recheckContentTarget(f.entry(name))
	}
	if !f.dir.IsStillAt(f.path) {
		if f.rules {
			return f.refuse(f.dir.Replaced(f.entry(name)))
		}
		return targetMoved(f.entry(name), nil)
	}
	return nil
}

func (f *mutationFolder) removeStage(name string) {
	if err := f.remove(name); err != nil && !os.IsNotExist(err) {
		slog.Warn("fs staging cleanup failed", "module", fsModule, "path", f.entry(name), "error", err, "receipt", true)
	}
}

// stagedWrite never truncates the destination, and returns the file it
// published. The last recheck detects observed external changes, but cannot
// provide compare-and-swap against external writers.
func stagedWrite(ctx context.Context, folder *mutationFolder, name string, data []byte, overwrite bool, before *fileSnapshot) (os.FileInfo, error) {
	mode := os.FileMode(0644)
	if before != nil {
		mode = before.info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	}
	f, stage, err := folder.createStage(mode)
	if err != nil {
		return nil, err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			folder.removeStage(stage)
		}
	}()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil && before != nil {
		err = folder.preserveMetadata(name, stage, f, before.info)
	}
	if err == nil {
		err = f.Sync()
	}
	var written os.FileInfo
	if err == nil {
		written, err = f.Stat()
	}
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	mutationStep("staged")
	// Everything above works on a private stage. Only the recheck and the
	// rename touch the shared path, so only they hold the in-process gate: a
	// slow read, sync or metadata copy no longer stalls every other fs mutation.
	unlock, err := beginMutation(ctx, "publish")
	if err != nil {
		return nil, err
	}
	defer unlock()
	if before != nil {
		if err = before.check(folder, name); err != nil {
			return nil, err
		}
	}
	// The path is already resolved whenever an existing file is replaced, so a
	// retargeted ancestor is detectable here, right before publication.
	path := folder.entry(name)
	if overwrite {
		if err = folder.recheckTarget(name); err != nil {
			return nil, err
		}
	}
	mutationStep("rechecked")
	if err = folder.publish(stage, name, overwrite, written); err != nil {
		var uncertain *publicationUncertain
		keepStage = errors.As(err, &uncertain)
		return nil, err
	}
	slog.InfoContext(ctx, "fs replacement published", "module", fsModule, "path", path, "folder_handle", folder.held(),
		"overwrite", overwrite, "guarded", before != nil, "external_guard", "prepublication_recheck_not_cas", "receipt", true)
	return written, nil
}

// Keep the typed mismatch visible through Registry's error-to-transcript path.
func mutationError(message string, err error) error {
	var typed *Error
	if errors.As(err, &typed) {
		return typed
	}
	return newToolError(CodePath, fmt.Sprintf("%s: %v", message, err), err)
}

type publicationUncertain struct{ err error }

func (e *publicationUncertain) Error() string { return e.err.Error() }
func (e *publicationUncertain) Unwrap() error { return e.err }
