package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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
	version, idle := transcriptEpochSnapshot(files)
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
	unlock, stable := lockTranscriptEpoch(files, version)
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

func walkRetainedWorkHome(ctx context.Context, root string, optional bool, visit func(seam.OpaqueID) error) (err error) {
	dir, err := os.Open(root)
	if errors.Is(err, os.ErrNotExist) && optional {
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
			name := entry.Name()
			if !strings.HasPrefix(name, "gen-") {
				continue
			}
			if !strings.HasSuffix(name, ".jsonl") {
				return fmt.Errorf("work replay: unrecognized transcript filename in %s", filepath.Base(root))
			}
			info, infoErr := entry.Info()
			if infoErr != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("work replay: invalid transcript file in %s: %v", filepath.Base(root), infoErr)
			}
			encoded := strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl")
			raw, decodeErr := hex.DecodeString(encoded)
			if decodeErr != nil || len(raw) == 0 || hex.EncodeToString(raw) != encoded || !boundedIdentity(string(raw), 512) {
				return fmt.Errorf("work replay: unreadable transcript identity in %s", filepath.Base(root))
			}
			if visitErr := visit(seam.OpaqueID(raw)); visitErr != nil {
				return visitErr
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("work replay: enumerate transcript home: %w", readErr)
		}
	}
}
