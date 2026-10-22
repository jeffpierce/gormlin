package main

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

// logTranscriptRestore records what the restore did to the transcript
// files. Setting work aside is a degradation the operator chose, so it is a
// WARN naming what is no longer active.
func logTranscriptRestore(log *slog.Logger, transcripts conversation.TranscriptRestoreReceipt, restored ledger.RestoreReceipt) {
	attrs := []any{"module", "ledger", "receipt", true, "mode", transcripts.Mode, "root", transcripts.Root,
		"set_aside_path", transcripts.SetAsidePath, "files", transcripts.Files, "files_rewritten", transcripts.FilesRewritten,
		"files_dropped", transcripts.FilesDropped, "lines_kept", transcripts.LinesKept, "lines_dropped", transcripts.LinesDropped,
		"other_entries", transcripts.OtherEntries, "conversations", strings.Join(transcripts.Conversations, ","),
		"taken_at", restored.TakenAt, "retained_ledger", restored.RetainedPath}
	switch transcripts.Mode {
	case "reconciled", "set_aside_for_rebuild":
		log.Warn("ledger restore set later work aside", attrs...)
	default:
		log.Info("ledger restore transcript receipt", attrs...)
	}
}

// printRestoreReceipt is the operator's receipt on stdout: what was
// restored, what was set aside, and that later work is no longer active.
func printRestoreReceipt(out io.Writer, receipt ledger.RestoreReceipt, transcripts conversation.TranscriptRestoreReceipt, maxSchema int) {
	taken := "unknown time"
	if !receipt.TakenAt.IsZero() {
		taken = receipt.TakenAt.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	fmt.Fprintf(out, "gormlin: ledger restored\n  ledger:   %s\n  from:     %s (taken %s)\n  schema:   %d\n  identity: %s\n  digest:   %s\n",
		receipt.LedgerPath, receipt.BackupPath, taken, receipt.SchemaVersion, receipt.LedgerIdentity, receipt.ContentDigest)
	fmt.Fprintf(out, "  Work recorded after %s (conversation turns, new conversations, settings, credentials, usage) is no longer active.\n", taken)
	if receipt.RetainedPath != "" {
		fmt.Fprintf(out, "  The replaced ledger, which still holds that work, is kept at: %s (%s)\n", receipt.RetainedPath, receipt.ReplacedCause)
	}
	switch transcripts.Mode {
	case "reconciled":
		fmt.Fprintf(out, "  Conversation transcripts: %d later lines in %d conversations were set aside (%d files rewritten, %d files of conversations made after the copy); the original folder is kept at: %s\n",
			transcripts.LinesDropped, len(transcripts.Conversations), transcripts.FilesRewritten, transcripts.FilesDropped, transcripts.SetAsidePath)
	case "set_aside_for_rebuild":
		fmt.Fprintf(out, "  Conversation transcripts: the copy predates transcript files, so the folder was set aside at %s and the next start rebuilds it from the restored ledger\n",
			transcripts.SetAsidePath)
	case "unchanged":
		fmt.Fprintf(out, "  Conversation transcripts: unchanged (%d files already match the restored ledger)\n", transcripts.Files)
	}
	if receipt.SchemaVersion < maxSchema {
		fmt.Fprintf(out, "  This build will upgrade it from schema %d to %d on its next start (a new safety copy is taken first).\n", receipt.SchemaVersion, maxSchema)
	}
}
