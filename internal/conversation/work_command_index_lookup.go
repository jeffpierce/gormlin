package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scanRetainedWorkCommand observes a command in every currently retained
// active and archived transcript: its admission line or its work decision,
// exactly once across them, or nothing. It reads only the transcripts the
// command index names for the command (work_command_index.go), so a command
// that was never sent reads no transcript at all; it used to read every
// retained byte (2 s for 623 transcripts) three times per work send.
//
// Under a pinned history (withWorkReplayPin) the named transcripts are read at
// the pinned instant. A transcript the index names that is no longer retained,
// or that holds no line for the command, is logged and passed over: either
// way it holds no evidence of the command.
func (s *Store) scanRetainedWorkCommand(ctx context.Context, command seam.OpaqueID) (out workReplayCommandRead, err error) {
	if !boundedIdentity(string(command), 512) {
		return out, fmt.Errorf("work replay: command identity is invalid")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	look, err := workCommandIndexFor(files).lookup(ctx, files, indexKey{id: command})
	if err != nil {
		return out, err
	}
	if look.unusable != nil {
		return out, fmt.Errorf("work replay: command index unavailable: %w", look.unusable)
	}
	return s.readIndexedWorkCommands(ctx, files, command, look)
}

// workTranscriptHasPosting queries only metadata from a strict transcript pin.
// A refused pin is never treated as evidence that the key is absent.
func workTranscriptHasPosting(ctx context.Context, files *TranscriptFiles, conversation string, key indexKey) (found bool, err error) {
	activePath, _, pathErr := files.path(conversation)
	if pathErr != nil {
		return false, pathErr
	}
	if _, statErr := os.Stat(activePath); errors.Is(statErr, os.ErrNotExist) {
		archivedPath, archiveErr := files.archivePath(conversation)
		if archiveErr != nil {
			return false, archiveErr
		}
		plain, gz, archiveErr := archivedForms(archivedPath)
		if archiveErr != nil {
			return false, archiveErr
		}
		if !plain && !gz {
			return false, nil
		}
		files, err = files.archiveView()
		if err != nil {
			return false, err
		}
	} else if statErr != nil {
		return false, statErr
	}
	posting, value := transcriptIndexByCommand, string(key.id)
	if key.operation {
		posting = transcriptIndexByOperation
	}
	started := time.Now()
	var metadataBytes int64
	var selected int
	defer func() {
		if err != nil {
			slog.Default().WarnContext(ctx, "work replay index lookup refused", "module", string(seam.ModuleConversation),
				"conversation_id", conversation, "operation_id", key.operation, "candidate_count", 0,
				"transcript_bytes_read", int64(0), "metadata_bytes_read", metadataBytes, "cause", err.Error(), "effect", "work replay cannot prove this key absent")
		}
	}()
	err = readTranscriptEvidence(ctx, files, conversation, "work_replay_lookup", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		err := read.iterate(ctx, transcriptIndexQuery{Posting: posting, Key: value}, func(transcriptIndexLocator) (bool, error) {
			selected++
			found = true
			return false, nil
		})
		metadataBytes = read.receipt.MetadataBytesRead
		return err
	})
	if err == nil {
		slog.Default().DebugContext(ctx, "work replay index lookup", "module", string(seam.ModuleConversation),
			"conversation_id", conversation, "operation_id", key.operation, "candidate_count", boolInt(found),
			"selected_entries", selected, "transcript_bytes_read", int64(0), "metadata_bytes_read", metadataBytes,
			"elapsed_ms", time.Since(started).Milliseconds(), "outcome", "qualified")
	}
	return found, err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// readIndexedWorkCommands reads the transcripts look names, and of the
// transcripts the index could not read, those whose bytes contain the id.
func (s *Store) readIndexedWorkCommands(ctx context.Context, files *TranscriptFiles, command seam.OpaqueID, look workCommandLookup) (out workReplayCommandRead, err error) {
	candidates := look.conversations
	slices.Sort(candidates)
	if len(candidates) > 0 {
		if err = prepareWorkReplayPin(ctx, files); err != nil {
			return out, err
		}
	}
	for _, conversation := range candidates {
		if err = ctx.Err(); err != nil {
			return workReplayCommandRead{}, err
		}
		retained, retainedErr := workCommandTranscriptRetained(ctx, files, conversation)
		if retainedErr != nil {
			return workReplayCommandRead{}, fmt.Errorf("work replay: inspect retained conversation %s: %w", conversation, retainedErr)
		}
		if !retained {
			// A deleted chat (by hand or from Admin, ruling gormlin:198) stays named in the index until restart; that is
			// expected, so it is said once per chat at DEBUG, not on every lookup.
			if _, said := notRetainedIndexed.LoadOrStore(conversation, struct{}{}); !said {
				slog.Default().Debug("work command index names a transcript that is not retained", "module", string(seam.ModuleConversation),
					"command_id", command, "conversation_id", conversation, "effect", "the command has no evidence there; the lookup goes on without it (said once per conversation)")
			}
			continue
		}
		found, readErr := s.readRetainedWorkCommand(ctx, seam.OpaqueID(conversation), command)
		if readErr != nil {
			return workReplayCommandRead{}, fmt.Errorf("work replay: inspect retained conversation %s: %w", conversation, readErr)
		}
		if !found.Found {
			if slices.Contains(look.conversations, conversation) {
				slog.Default().Warn("work command index disagrees with the transcript", "module", string(seam.ModuleConversation),
					"command_id", command, "conversation_id", conversation,
					"cause", "the index names this transcript but it holds no admission or decision of the command (a failed write, or one not yet finished)",
					"effect", "the command has no evidence there; the lookup goes on without it")
			}
			continue
		}
		if out.Found {
			return workReplayCommandRead{}, fmt.Errorf("work replay: command appears in multiple retained conversations")
		}
		out = found
	}
	if err = ctx.Err(); err != nil {
		return workReplayCommandRead{}, err
	}
	return out, nil
}

// notRetainedIndexed holds the conversations the index named that were no longer retained, once logged.
var notRetainedIndexed sync.Map

// workCommandTranscriptRetained says whether conversation has a transcript in
// either home: at the pinned instant under a pin, else now.
func workCommandTranscriptRetained(ctx context.Context, files *TranscriptFiles, conversation string) (bool, error) {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		pin, err := holder.get()
		if err != nil {
			return false, err
		}
		_, pinned := pin.byID[conversation]
		return pinned, nil
	}
	defer files.lockConv(conversation, "work_command_index")()
	active, _, err := files.path(conversation)
	if err != nil {
		return false, err
	}
	archived, err := files.archivePath(conversation)
	if err != nil {
		return false, err
	}
	_, activeErr := os.Stat(active)
	if activeErr != nil && !errors.Is(activeErr, os.ErrNotExist) {
		return false, activeErr
	}
	plain, gz, err := archivedForms(archived)
	return activeErr == nil || plain || gz, err
}

// unreadTranscriptPath is the plain path of conversation's transcript in the
// home that has it; transcriptMentions reads its compressed form when only
// that exists, and reads as present any file it cannot open.
func unreadTranscriptPath(files *TranscriptFiles, conversation string) string {
	active := filepath.Join(files.root, transcriptFileName(conversation))
	if _, err := os.Stat(active); err == nil {
		return active
	}
	archived, err := files.archivePath(conversation) // its month folder, or the flat archive folder
	if err != nil {
		return filepath.Join(files.archiveRoot(), transcriptFileName(conversation))
	}
	return archived
}
