package conversation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scanRetainedWorkCommand observes all currently retained active and archived
// transcripts. The version result is always 0 (see replayEpochSnapshot): it is
// no fence, and nothing refuses because a transcript changed while it ran.
//
// A transcript whose bytes do not contain the command id cannot hold an
// admission or decision of that command, so it is skipped without being parsed
// (transcriptMentions). Parsing every retained transcript took 8 to 11 s for a
// home of 433 transcripts (1.2 GB), and the DAG reconcile makes one lookup per
// child command in series, so eight of them used the 90 s it allows and the
// inspect ended with context deadline exceeded.
func (s *Store) scanRetainedWorkCommand(ctx context.Context, command seam.OpaqueID) (out workReplayCommandRead, version uint64, err error) {
	if !boundedIdentity(string(command), 512) {
		return out, 0, fmt.Errorf("work replay: command identity is invalid")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, 0, err
	}
	if _, _, err = replayEpochSnapshot(ctx, files); err != nil {
		return out, 0, err
	}
	started := time.Now()
	var tally scanTally
	for _, home := range []struct {
		path     string
		optional bool
	}{{files.root, false}, {files.archiveRoot(), true}} {
		if err = s.scanWorkCommandHome(ctx, home.path, home.optional, command, &out, &tally); err != nil {
			return workReplayCommandRead{}, 0, err
		}
	}
	slog.Default().Info("conversation work replay scanned", "module", string(seam.ModuleConversation), "command_id", command,
		"transcripts", tally.visited, "parsed", tally.parsed, "skipped_without_command_id", tally.visited-tally.parsed, "compressed_archived_scanned", tally.compressed,
		"found", out.Found, "elapsed_ms", time.Since(started).Milliseconds())
	return out, 0, nil
}

// scanTally counts what one scanRetainedWorkCommand did.
type scanTally struct{ visited, parsed, compressed int }

func (s *Store) scanWorkCommandHome(ctx context.Context, root string, optional bool, command seam.OpaqueID, out *workReplayCommandRead, tally *scanTally) (err error) {
	return walkRetainedWorkHome(ctx, root, optional, func(id seam.OpaqueID) error {
		tally.visited++
		mentions, compressed := transcriptMentionsIn(filepath.Join(root, transcriptFileName(string(id))), string(command))
		if compressed {
			tally.compressed++
		}
		if !mentions {
			return nil
		}
		tally.parsed++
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
