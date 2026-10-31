package conversation

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The transcript folder is <data root>/transcripts. The homes carry their data
// root through Homes(); the files opened for it are cached here so every
// caller of one data root shares one in-process view of each transcript.
var transcriptFileRegistry = struct {
	sync.RWMutex
	byHomes map[*homes.Homes]*TranscriptFiles
	last    *TranscriptFiles
}{byHomes: make(map[*homes.Homes]*TranscriptFiles)}

func registerTranscriptFiles(l *homes.Homes, files *TranscriptFiles) error {
	if l == nil || files == nil {
		return errors.New("conversation transcript file registration requires homes and files")
	}
	transcriptFileRegistry.Lock()
	defer transcriptFileRegistry.Unlock()
	if prior := transcriptFileRegistry.byHomes[l]; prior != nil && prior.root != files.root {
		return errors.New("conversation transcript files already use another root for these homes")
	}
	transcriptFileRegistry.byHomes[l] = files
	transcriptFileRegistry.last = files
	return nil
}

// defaultTranscriptFiles is the most recently opened transcript folder, for
// functions that are reached without homes or a Store in hand.
func defaultTranscriptFiles() *TranscriptFiles {
	transcriptFileRegistry.RLock()
	defer transcriptFileRegistry.RUnlock()
	return transcriptFileRegistry.last
}

func transcriptFilesForHomes(l *homes.Homes) *TranscriptFiles {
	if l == nil {
		return nil
	}
	transcriptFileRegistry.RLock()
	defer transcriptFileRegistry.RUnlock()
	return transcriptFileRegistry.byHomes[l]
}

// transcriptFilesForAuthority returns the transcripts of the homes data
// root, opening <root>/transcripts the first time.
func transcriptFilesForAuthority(_ context.Context, l *homes.Homes) (*TranscriptFiles, bool, error) {
	if l == nil {
		return nil, false, errors.New("transcript authority requires open homes")
	}
	if files := transcriptFilesForHomes(l); files != nil {
		return files, true, nil
	}
	dir, err := l.Files.Path("transcripts")
	if err != nil {
		return nil, false, err
	}
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		return nil, false, err
	}
	if err := registerTranscriptFiles(l, files); err != nil {
		return nil, false, err
	}
	slog.Default().Info("conversation transcripts opened", "module", string(seam.ModuleConversation), "root", dir)
	return files, true, nil
}
