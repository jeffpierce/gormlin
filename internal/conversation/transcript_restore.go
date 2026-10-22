package conversation

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// TranscriptRestoreReceipt says what a ledger restore did to the profile's
// transcript files.
type TranscriptRestoreReceipt struct {
	Root string `json:"root"`
	// Mode is absent (no transcript folder), unchanged (every line is still
	// referenced), reconciled (lines and files written after the copy were
	// set aside), or set_aside_for_rebuild (the copy predates transcript
	// files; boot rebuilds them from the restored bodies).
	Mode           string   `json:"mode"`
	SetAsidePath   string   `json:"set_aside_path,omitempty"`
	Files          int      `json:"files"`
	FilesRewritten int      `json:"files_rewritten"`
	FilesDropped   int      `json:"files_dropped"`
	LinesKept      int      `json:"lines_kept"`
	LinesDropped   int      `json:"lines_dropped"`
	OtherEntries   int      `json:"other_entries"`
	Conversations  []string `json:"conversations,omitempty"`
}

// TranscriptRestore is the ledger.RestoreCompanion for the transcript files.
// The files are append-only and keyed by conversation/generation/role, so a
// conversation that kept going after the copy would collide with its own
// later lines on its next turn. Before activation the whole folder moves to
// <ledger dir>/replaced/transcripts-<stamp> (never deleted) and a folder
// holding exactly the lines the restored ledger references takes its place.
type TranscriptRestore struct {
	Root, AsideDir string
	Receipt        TranscriptRestoreReceipt
	index          transcriptRefIndex
	plans          []transcriptFilePlan
	applied        bool
}

var _ ledger.RestoreCompanion = (*TranscriptRestore)(nil)

// Prepare reads the copy's transcript references and plans the folder; a
// copy whose referenced entries are not in the files is refused.
func (r *TranscriptRestore) Prepare(ctx context.Context, backupPath string) error {
	r.Receipt = TranscriptRestoreReceipt{Root: r.Root, Mode: "absent"}
	db, err := ledger.OpenReadOnlyFile(ctx, backupPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if r.index, err = readTranscriptRefIndex(ctx, db); err != nil {
		return fmt.Errorf("read the copy's transcript references: %w", err)
	}
	if info, err := os.Stat(r.Root); errors.Is(err, os.ErrNotExist) {
		if r.index.ok && len(r.index.refs) > 0 {
			return &ledger.RestoreRefusal{Check: "transcripts_diverged", Detail: fmt.Sprintf(
				"the copy refers to messages of %d conversations, but the transcript folder %q does not exist", len(r.index.refs), r.Root)}
		}
		return nil
	} else if err != nil || !info.IsDir() {
		return fmt.Errorf("inspect transcript folder %q: %v", r.Root, err)
	}
	if !r.index.ok {
		r.Receipt.Mode = "set_aside_for_rebuild"
		return nil
	}
	plans, missing, other, err := planTranscriptFiles(r.Root, r.index)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return &ledger.RestoreRefusal{Check: "transcripts_diverged", Detail: fmt.Sprintf(
			"the copy refers to conversation messages that are not in %q, so restoring it would leave them unreadable: %s",
			r.Root, strings.Join(firstN(missing, 10), "; "))}
	}
	r.plans, r.Receipt.Files, r.Receipt.OtherEntries, r.Receipt.Mode = plans, len(plans), other, "unchanged"
	for _, plan := range plans {
		r.Receipt.LinesKept += plan.keep
		r.Receipt.LinesDropped += plan.drop
		switch {
		case plan.keep == 0:
			r.Receipt.FilesDropped++
		case plan.drop > 0:
			r.Receipt.FilesRewritten++
		}
		if plan.drop > 0 {
			r.Receipt.Mode = "reconciled"
			r.Receipt.Conversations = append(r.Receipt.Conversations, plan.conversationID)
		}
	}
	return nil
}

// Apply sets the folder aside and, for a reconcile, puts the referenced
// lines back byte for byte.
func (r *TranscriptRestore) Apply(ctx context.Context) error {
	if r.Receipt.Mode != "reconciled" && r.Receipt.Mode != "set_aside_for_rebuild" {
		return nil
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	if err := os.MkdirAll(r.AsideDir, 0o700); err != nil {
		return err
	}
	aside := filepath.Join(r.AsideDir, "transcripts-"+stamp)
	if r.Receipt.Mode == "set_aside_for_rebuild" {
		if err := os.Rename(r.Root, aside); err != nil {
			return fmt.Errorf("set the transcript folder aside: %w", err)
		}
		r.Receipt.SetAsidePath, r.applied = aside, true
		return nil
	}
	staged := r.Root + ".restore-" + stamp
	if err := os.MkdirAll(staged, 0o700); err != nil {
		return err
	}
	for _, plan := range r.plans {
		if plan.keep == 0 {
			continue
		}
		if err := writeReferencedLines(ctx, filepath.Join(r.Root, plan.name), filepath.Join(staged, plan.name), plan.conversationID, r.index.refs[plan.conversationID]); err != nil {
			return fmt.Errorf("write reconciled transcript %s (partial folder kept at %q): %w", plan.name, staged, err)
		}
	}
	if err := os.Rename(r.Root, aside); err != nil {
		return fmt.Errorf("set the transcript folder aside (reconciled folder kept at %q): %w", staged, err)
	}
	if err := os.Rename(staged, r.Root); err != nil {
		return errors.Join(fmt.Errorf("activate the reconciled transcript folder: %w", err), os.Rename(aside, r.Root))
	}
	r.Receipt.SetAsidePath, r.applied = aside, true
	return nil
}

// Undo puts the original folder back after a failed ledger activation; the
// reconciled folder is kept beside it, not deleted.
func (r *TranscriptRestore) Undo() error {
	if !r.applied {
		return nil
	}
	r.applied = false
	if _, err := os.Stat(r.Root); err == nil {
		if err := os.Rename(r.Root, r.Receipt.SetAsidePath+"-unused"); err != nil {
			return err
		}
	}
	return os.Rename(r.Receipt.SetAsidePath, r.Root)
}

func writeReferencedLines(ctx context.Context, source, target, conversationID string, refs map[string]string) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writer := bufio.NewWriter(out)
	walkErr := eachReferencedLine(source, conversationID, refs, func(raw []byte, _ string, keep bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !keep {
			return nil
		}
		if _, err := writer.Write(raw); err != nil {
			return err
		}
		return writer.WriteByte('\n')
	})
	flushErr := writer.Flush()
	syncErr := out.Sync()
	return errors.Join(walkErr, flushErr, syncErr, out.Close())
}

func firstN(items []string, n int) []string {
	if len(items) <= n {
		return items
	}
	return append(append([]string(nil), items[:n]...), fmt.Sprintf("and %d more", len(items)-n))
}
