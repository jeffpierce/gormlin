package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

// openBootTranscriptStore opens <data root>/transcripts before any window,
// recovery, or headless transcript consumer can read the opened ledger. The
// folder is always the one inside the data root: a copied or moved profile
// reads its own transcripts, whatever folder an earlier run recorded.
func openBootTranscriptStore(ctx context.Context, l *ledger.Ledger, cfg config.Config, profile bootProfile, log *slog.Logger) (*conversation.Store, error) {
	profileRoot, err := filepath.Abs(filepath.Clean(cfg.DataRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve transcript profile: %w", err)
	}
	root := filepath.Join(profileRoot, "transcripts")
	store := conversation.NewStore(l, log)
	savedRoot, recorded, bodies, err := bootTranscriptAuthority(ctx, l)
	if err != nil {
		return nil, err
	}
	mode := "enabled"
	switch {
	case !recorded && bodies > 0:
		backupDir := filepath.Join(profileRoot, "backups", "transcript-migration-v1")
		if err := os.MkdirAll(backupDir, 0700); err != nil {
			return nil, fmt.Errorf("create retained transcript backup directory: %w", err)
		}
		receipt, err := conversation.MigrateProfileTranscripts(ctx, store, profileRoot, root, filepath.Join(backupDir, "source-ledger.db"))
		if err != nil {
			return nil, fmt.Errorf("migrate transcript bodies from retained snapshot: %w", err)
		}
		log.Info("transcript migration completed", "module", "conversation", "receipt", true,
			"migration_id", receipt.MigrationID, "ledger_identity", receipt.LedgerIdentity,
			"backup_path", receipt.BackupPath, "backup_digest", receipt.BackupDigest,
			"message_count", receipt.MessageCount, "result_count", receipt.ResultCount,
			"correspondence_digest", receipt.CorrespondenceDigest, "source_bodies_retained", true)
		mode = "migrated-profile"
	default:
		if err := store.EnableTranscriptFiles(ctx, root); err != nil {
			return nil, err
		}
		if !recorded {
			mode = "fresh"
		} else if !sameTranscriptPath(savedRoot, root) {
			mode = "profile-moved"
		}
	}
	log.Info("transcript authority selected", "module", "conversation", "receipt", true,
		"authority", "plaintext-jsonl", "mode", mode, "ledger_identity", l.Identity(), "root", root, "previous_root", savedRoot)
	return store, nil
}

// bootTranscriptAuthority reports the folder an earlier run recorded, whether
// one was recorded, and, for a profile that predates transcript files, how
// many bodies still live in SQL and need moving.
func bootTranscriptAuthority(ctx context.Context, l *ledger.Ledger) (string, bool, int64, error) {
	read, err := l.BeginRead(ctx)
	if err != nil {
		return "", false, 0, err
	}
	defer read.Close()
	var root string
	err = read.QueryRow(ctx, `SELECT transcript_root FROM conversation_transcript_file_authority WHERE ledger_identity=?`, l.Identity()).Scan(&root)
	if err == nil {
		return root, true, 0, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, 0, fmt.Errorf("read transcript authority: %w", err)
	}
	var bodies int64
	err = read.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM messages)+(SELECT COUNT(*) FROM conversation_frames WHERE event_key='result' AND schema_version='gormlin.message.result.v1')`).Scan(&bodies)
	return "", false, bodies, err
}

func sameTranscriptPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
