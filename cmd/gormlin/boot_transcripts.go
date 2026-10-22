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

// openBootTranscriptStore selects one body authority before any window,
// recovery, or headless transcript consumer can read the opened ledger.
func openBootTranscriptStore(ctx context.Context, l *ledger.Ledger, cfg config.Config, profile bootProfile, log *slog.Logger) (*conversation.Store, error) {
	profileRoot, err := filepath.Abs(filepath.Clean(cfg.DataRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve transcript profile: %w", err)
	}
	root := filepath.Join(profileRoot, "transcripts")
	store := conversation.NewStore(l, log)
	savedRoot, bodies, err := bootTranscriptAuthority(ctx, l)
	if err != nil {
		return nil, err
	}
	mode := "enabled"
	switch {
	case savedRoot != "" && !sameTranscriptPath(savedRoot, root):
		if !verifiedTranscriptProfileCopy(profile, cfg, l) {
			return nil, fmt.Errorf("transcript root %q differs from profile root %q without a verified copied-profile relocation", savedRoot, root)
		}
		if err := conversation.RelocateCopiedProfileTranscriptRoot(ctx, store, profileRoot, root); err != nil {
			return nil, err
		}
		mode = "relocated-profile"
	case savedRoot == "" && bodies > 0:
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
		if savedRoot == "" {
			mode = "fresh"
		}
	}
	log.Info("transcript authority selected", "module", "conversation", "receipt", true,
		"authority", "plaintext-jsonl", "mode", mode, "ledger_identity", l.Identity(), "root", root)
	return store, nil
}

func bootTranscriptAuthority(ctx context.Context, l *ledger.Ledger) (string, int64, error) {
	read, err := l.BeginRead(ctx)
	if err != nil {
		return "", 0, err
	}
	defer read.Close()
	var root string
	err = read.QueryRow(ctx, `SELECT transcript_root FROM conversation_transcript_file_authority WHERE ledger_identity=?`, l.Identity()).Scan(&root)
	if err == nil {
		if strings.TrimSpace(root) == "" {
			return "", 0, errors.New("recorded transcript authority has an empty root")
		}
		return root, 0, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", 0, fmt.Errorf("read transcript authority: %w", err)
	}
	var bodies int64
	err = read.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM messages)+(SELECT COUNT(*) FROM conversation_frames WHERE event_key='result' AND schema_version='gormlin.message.result.v1')`).Scan(&bodies)
	return "", bodies, err
}

func sameTranscriptPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func verifiedTranscriptProfileCopy(profile bootProfile, cfg config.Config, l *ledger.Ledger) bool {
	relocation := profile.options.ProfileRelocation
	if relocation == nil {
		return false
	}
	receipt := relocation.AdoptionReceipt
	if receipt.CopyID == "" || receipt.LedgerBackup == nil || receipt.LedgerBackup.LedgerIdentity != l.Identity() || receipt.LedgerBackup.IntegrityCheck != "ok" {
		return false
	}
	if receipt.Outcome != "copied" && receipt.Outcome != "recovered_interrupted_target" && receipt.Outcome != "recovered_published_copy" {
		return false
	}
	return sameTranscriptPath(receipt.TargetRoot, cfg.DataRoot) &&
		sameTranscriptPath(receipt.TargetRoot, profile.root) &&
		sameTranscriptPath(filepath.Join(receipt.TargetRoot, receipt.TargetLedgerRelative), l.Path())
}
