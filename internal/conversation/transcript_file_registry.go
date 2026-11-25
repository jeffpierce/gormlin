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

// installTranscriptFiles returns the single in-process transcript authority for
// one Homes. Callers must use the returned object, including when they raced an
// earlier installer.
func installTranscriptFiles(l *homes.Homes, files *TranscriptFiles) (*TranscriptFiles, bool, error) {
	if l == nil || files == nil {
		return nil, false, errors.New("conversation transcript file registration requires homes and files")
	}
	transcriptFileRegistry.Lock()
	defer transcriptFileRegistry.Unlock()
	if prior := transcriptFileRegistry.byHomes[l]; prior != nil {
		if prior.root != files.root {
			return nil, false, errors.New("conversation transcript files already use another root for these homes")
		}
		transcriptFileRegistry.last = prior
		return prior, true, nil
	}
	transcriptFileRegistry.byHomes[l] = files
	transcriptFileRegistry.last = files
	return files, false, nil
}

// A deliberate reopen re-reads disk without replacing the shared locks. Each parsed state is dropped under its own
// conversation's state lock, one conversation at a time, and only while it is
// still the state that was seen: a goroutine in the middle of an append keeps
// the state it is appending to until it is done, and no conversation waits for
// another's lock. The next reader of a dropped conversation parses it again.
func refreshTranscriptFiles(files *TranscriptFiles) {
	dropped := 0
	for id, seen := range files.openIDs() {
		unlock := files.lockConv(id, "refresh")
		if files.dropOpenIf(id, seen) {
			dropped++
		}
		unlock()
	}
	files.forgetEvicted() // a reopen derives every transcript from disk again, dropped ones too
	slog.Default().Info("conversation transcripts reopened", "module", string(seam.ModuleConversation), "dropped", dropped)
}

// registerTranscriptFiles retains the historical explicit-reopen behavior.
func registerTranscriptFiles(l *homes.Homes, files *TranscriptFiles) error {
	canonical, reused, err := installTranscriptFiles(l, files)
	if err == nil && reused {
		refreshTranscriptFiles(canonical)
	}
	return err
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
	files, _, err = installTranscriptFiles(l, files)
	if err != nil {
		return nil, false, err
	}
	slog.Default().Info("conversation transcripts opened", "module", string(seam.ModuleConversation), "root", dir)
	return files, true, nil
}
