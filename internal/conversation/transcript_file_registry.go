package conversation

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The transcript folder is <data root>/transcripts. A ledger carries its data
// root through Homes(); the files opened for it are cached here so every
// caller of one data root shares one in-process view of each transcript.
var transcriptFileRegistry = struct {
	sync.RWMutex
	byLedger map[*ledger.Ledger]*TranscriptFiles
	last     *TranscriptFiles
}{byLedger: make(map[*ledger.Ledger]*TranscriptFiles)}

func registerTranscriptFiles(l *ledger.Ledger, files *TranscriptFiles) error {
	if l == nil || files == nil {
		return errors.New("conversation transcript file registration requires a ledger and files")
	}
	transcriptFileRegistry.Lock()
	defer transcriptFileRegistry.Unlock()
	if prior := transcriptFileRegistry.byLedger[l]; prior != nil && prior.root != files.root {
		return errors.New("conversation transcript files already use another root for this ledger")
	}
	transcriptFileRegistry.byLedger[l] = files
	transcriptFileRegistry.last = files
	return nil
}

// defaultTranscriptFiles is the most recently opened transcript folder, for
// functions that are reached without a ledger or a Store in hand.
func defaultTranscriptFiles() *TranscriptFiles {
	transcriptFileRegistry.RLock()
	defer transcriptFileRegistry.RUnlock()
	return transcriptFileRegistry.last
}

func transcriptFilesForLedger(l *ledger.Ledger) *TranscriptFiles {
	if l == nil {
		return nil
	}
	transcriptFileRegistry.RLock()
	defer transcriptFileRegistry.RUnlock()
	return transcriptFileRegistry.byLedger[l]
}

// transcriptFilesForAuthority returns the transcripts of the ledger's data
// root, opening <root>/transcripts the first time.
func transcriptFilesForAuthority(_ context.Context, l *ledger.Ledger) (*TranscriptFiles, bool, error) {
	if l == nil {
		return nil, false, errors.New("transcript authority requires an open ledger")
	}
	if files := transcriptFilesForLedger(l); files != nil {
		return files, true, nil
	}
	dir, err := l.Homes().Files.Path("transcripts")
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
