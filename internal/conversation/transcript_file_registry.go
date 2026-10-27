package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

var transcriptFileRegistry = struct {
	sync.RWMutex
	byLedger map[*ledger.Ledger]*TranscriptFiles
}{byLedger: make(map[*ledger.Ledger]*TranscriptFiles)}

func registerTranscriptFiles(l *ledger.Ledger, files *TranscriptFiles) error {
	if l == nil || files == nil || l.Identity() == "" {
		return errors.New("conversation transcript file registration requires ledger identity and files")
	}
	transcriptFileRegistry.Lock()
	defer transcriptFileRegistry.Unlock()
	if prior := transcriptFileRegistry.byLedger[l]; prior != nil {
		if prior.root == files.root {
			transcriptFileRegistry.byLedger[l] = files
			return nil
		}
		return errors.New("conversation transcript files already use another root for this ledger")
	}
	transcriptFileRegistry.byLedger[l] = files
	return nil
}

func transcriptFilesForLedger(l *ledger.Ledger) *TranscriptFiles {
	if l == nil || l.Identity() == "" {
		return nil
	}
	transcriptFileRegistry.RLock()
	defer transcriptFileRegistry.RUnlock()
	return transcriptFileRegistry.byLedger[l]
}

// transcriptFilesForAuthority returns the transcripts this run opened. A
// profile whose bodies live in files but were not opened is an error, never a
// reason to read the empty SQL body columns.
func transcriptFilesForAuthority(ctx context.Context, l *ledger.Ledger) (*TranscriptFiles, bool, error) {
	if l == nil {
		return nil, false, errors.New("transcript authority requires an open ledger")
	}
	if files := transcriptFilesForLedger(l); files != nil {
		return files, true, nil
	}
	read, err := l.BeginRead(ctx)
	if err != nil {
		return nil, false, err
	}
	defer read.Close()
	var tableCount int
	if err := read.QueryRow(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='conversation_transcript_file_authority'`).Scan(&tableCount); err != nil {
		return nil, false, err
	}
	if tableCount == 0 {
		return nil, false, nil
	}
	var root string
	err = read.QueryRow(ctx, `SELECT transcript_root FROM conversation_transcript_file_authority WHERE ledger_identity=?`, l.Identity()).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read durable transcript file authority: %w", err)
	}
	return nil, true, fmt.Errorf("this profile's transcripts (last opened from %q) were not opened in this run", root)
}
