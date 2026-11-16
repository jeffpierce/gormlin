package conversation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scanRetainedWorkCommand observes all currently retained active and archived
// transcripts. The token is only an in-process mutation fence, not proof that
// an explicitly deleted transcript never existed.
func (s *Store) scanRetainedWorkCommand(ctx context.Context, command seam.OpaqueID) (out workReplayCommandRead, version uint64, err error) {
	if !boundedIdentity(string(command), 512) {
		return out, 0, fmt.Errorf("work replay: command identity is invalid")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, 0, err
	}
	version, idle, err := replayEpochSnapshot(ctx, files)
	if err != nil {
		return out, 0, err
	}
	if !idle {
		return out, 0, fmt.Errorf("work replay: transcript mutation is in progress")
	}
	for _, home := range []struct {
		path     string
		optional bool
	}{{files.root, false}, {files.archiveRoot(), true}} {
		if err = s.scanWorkCommandHome(ctx, home.path, home.optional, command, &out); err != nil {
			return workReplayCommandRead{}, 0, err
		}
	}
	unlock, stable := lockReplayEpoch(ctx, files, version)
	if !stable {
		return workReplayCommandRead{}, 0, fmt.Errorf("work replay: retained transcript inventory changed")
	}
	unlock()
	return out, version, nil
}

func (s *Store) scanWorkCommandHome(ctx context.Context, root string, optional bool, command seam.OpaqueID, out *workReplayCommandRead) (err error) {
	return walkRetainedWorkHome(ctx, root, optional, func(id seam.OpaqueID) error {
		found, readErr := s.readRetainedWorkCommand(ctx, id, command)
		if readErr != nil {
			return fmt.Errorf("work replay: inspect retained conversation %s: %w", id, readErr)
		}
		if found.Found {
			if out.Found {
				return fmt.Errorf("work replay: command appears in multiple retained conversations")
			}
			*out = found
		}
		return nil
	})
}

// walkRetainedWorkHome visits every retained transcript in root. Under a
// pinned history it visits exactly the pinned ones: a transcript created after
// the pinned instant was empty then, and a pinned one missing from root fails.
func walkRetainedWorkHome(ctx context.Context, root string, optional bool, visit func(seam.OpaqueID) error) (err error) {
	pin, err := workReplayPinForDir(ctx, root)
	if err != nil {
		return err
	}
	pinnedSeen := 0
	dir, err := os.Open(root)
	if errors.Is(err, os.ErrNotExist) && optional && (pin == nil || pin.inDir[root] == 0) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("work replay: open transcript home: %w", err)
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			id, keep, nameErr := retainedTranscriptName(entry, root)
			if nameErr != nil {
				return nameErr
			}
			if !keep {
				continue
			}
			if pin != nil {
				if !pin.byPath[filepath.Join(root, entry.Name())] {
					continue
				}
				pinnedSeen++
			}
			if visitErr := visit(id); visitErr != nil {
				return visitErr
			}
		}
		if readErr == io.EOF {
			if pin != nil && pinnedSeen != pin.inDir[root] {
				return fmt.Errorf("work replay: transcript placement changed during inspection")
			}
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("work replay: enumerate transcript home: %w", readErr)
		}
	}
}
