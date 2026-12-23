package fs

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// moveSource is the file a move or a copy takes, held from its check on.
type moveSource struct {
	path   string
	folder *mutationFolder // nil for a copy
	name   string
	info   os.FileInfo // what the source leads to
	// entry is the source itself, a link not followed, which is what moves.
	// Only a move in open folders is held to it.
	entry os.FileInfo
	file  *os.File // a copy's source, open since its check
}

var errMoveSourceReplaced = errors.New("the source was replaced by another file after it was checked")

// openMoveSource opens the folder a move takes its source from. A copy only
// reads the source, which may be anywhere the agent may read, so at the Project
// tier, and where path rules can decide the call, it is the file that is opened.
func openMoveSource(ctx context.Context, path string, copyMode bool) (*moveSource, error) {
	source := &moveSource{path: path}
	var err error
	switch {
	case copyMode && (tools.ReadBoundaryFrom(ctx) != nil || tools.DecidedByRules(ctx, path)):
		if source.file, err = OpenRead(ctx, "move", path); err != nil {
			return nil, err
		}
		source.info, err = source.file.Stat()
	case copyMode:
		source.info, err = os.Stat(path)
	default:
		if source.folder, source.name, err = openFolder(ctx, "move", path); err != nil {
			source.folder.close()
			return nil, err
		}
		if source.folder.held() {
			if source.entry, err = source.folder.lstat(source.name); err != nil {
				return source, err
			}
		}
		source.info, err = source.folder.stat(source.name)
	}
	return source, err
}

// checkInside refuses the move of a folder when the operator's rules do not
// allow this agent to move something in it. What lies behind a link stays where
// it is. A copy takes a single file, and an overwrite replaces nothing but a
// file or an empty folder: the call itself was decided about those.
// destination is where the folder goes.
func (s *moveSource) checkInside(ctx context.Context, destination string) error {
	if s.folder == nil {
		return nil
	}
	info, err := s.folder.lstat(s.name)
	if err != nil {
		return newToolError(CodePath, fmt.Sprintf("the source %q could not be looked at", s.path), err)
	}
	if !info.IsDir() {
		return nil // decided when the call was
	}
	err = tools.CheckInside(ctx, s.folder.dir, s.name, s.path, info, destination)
	if errors.Is(err, tools.ErrInsideReplaced) {
		return s.folder.refuse(s.folder.dir.Replaced(s.path))
	}
	return err
}

// checkLinked refuses to copy what a link leads to where the operator's rules do
// not allow it. A yes to the call was about that too, when it was seen then that
// the move goes to another file system.
func (s *moveSource) checkLinked(ctx context.Context) error {
	entry := s.entry
	if entry == nil { // no rule is about a path, so none depends on what is there
		var err error
		if entry, err = s.folder.lstat(s.name); err != nil {
			return newToolError(CodePath, fmt.Sprintf("the source %q could not be looked at", s.path), err)
		}
	}
	if !tools.LeadsElsewhere(entry) {
		return nil
	}
	verdict, ok := tools.MayCopyLinked(ctx, s.path)
	switch {
	case ok:
		return nil
	case s.folder.refuse == nil:
		return readRefused(ctx, "move", verdict)
	}
	return s.folder.refuse(verdict)
}

func (s *moveSource) close() {
	if s == nil {
		return
	}
	s.folder.close()
	if s.file != nil {
		_ = s.file.Close()
	}
}

// open opens the file to copy. At the Project tier it must be the one checked.
func (s *moveSource) open() (*os.File, error) {
	if !s.folder.held() {
		return os.Open(s.path)
	}
	file, err := s.folder.open(s.name)
	if err != nil {
		return nil, err
	}
	if info, err := file.Stat(); err != nil || !os.SameFile(info, s.info) {
		_ = file.Close()
		return nil, errors.Join(errMoveSourceReplaced, err)
	}
	return file, nil
}

func (s *moveSource) copyTo(ctx context.Context, to *mutationFolder, name string, overwrite bool) (*copiedIdentity, error) {
	if s.file != nil {
		return copyFile(ctx, s, s.file, to, name, overwrite)
	}
	file, err := s.open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return copyFile(ctx, s, file, to, name, overwrite)
}

// recheck compares the source with the copy before the copy is published. At
// the Project tier the open file is the one that was checked, and a source to
// be moved must still be in its folder; at the others it is looked up again.
func (s *moveSource) recheck(in *os.File, copied *copiedIdentity) error {
	if s.folder.held() {
		if entry, err := s.folder.lstat(s.name); err != nil || !os.SameFile(entry, s.entry) {
			return errors.Join(errMoveSourceReplaced, err)
		}
	}
	if s.file != nil || s.folder.held() {
		return copied.check(in)
	}
	again, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer again.Close()
	return copied.check(again)
}

// retireCopiedSource removes a source whose bytes are already published at the
// destination, without deleting bytes that changed after the copy. The source
// is first renamed to a private name in its own directory, so the check and the
// removal act on the file this move holds, not on whatever a concurrent writer
// leaves at the public name. A changed source is put back under its own name
// with a no-replace rename and kept. entry is the source as it was checked,
// known at the Project tier: another entry in its place is not even renamed.
func retireCopiedSource(folder *mutationFolder, name string, copied *copiedIdentity, entry os.FileInfo) error {
	mutationStep("copied")
	private, err := folder.takeAside(name, entry)
	if err != nil {
		return err
	}
	source := folder.entry(name)
	if err := checkAside(folder, private, copied); err != nil {
		if restoreErr := folder.rename(private, folder, name, false, nil); restoreErr != nil {
			return fmt.Errorf("the source %q changed after it was copied and could not be put back under that name; it is retained at %q: %w: %v", source, folder.entry(private), err, restoreErr)
		}
		return fmt.Errorf("the source %q changed after it was copied; it was put back and retained: %w", source, err)
	}
	return folder.remove(private)
}

func checkAside(folder *mutationFolder, private string, copied *copiedIdentity) error {
	file, err := folder.open(private)
	if err != nil {
		return err
	}
	defer file.Close()
	return copied.check(file)
}
