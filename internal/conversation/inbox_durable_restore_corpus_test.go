package conversation

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

// TestInboxRestoreBootMatchesWholeReadOnCopies is an opt-in witness. It must
// point at a copy, never the live transcripts directory.
func TestInboxRestoreBootMatchesWholeReadOnCopies(t *testing.T) {
	root := os.Getenv("GORMLIN_BOOT_WITNESS_ROOT")
	if root == "" {
		t.Skip("set GORMLIN_BOOT_WITNESS_ROOT to a transcript copy")
	}
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	homes := []struct {
		files    *TranscriptFiles
		archived bool
	}{{files, false}}
	archive, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	homes = append(homes, struct {
		files    *TranscriptFiles
		archived bool
	}{archive, true})
	var filesChecked, oldRowsTotal, newRowsTotal, oldBytes, newBytes, oldMS, newMS int64
	var admissionFiles, oldOpenTotal, newOpenTotal, admissionOldBytes, admissionNewBytes, admissionOldMS, admissionNewMS int64
	for _, home := range homes {
		entries, err := home.files.summaries(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if len(entry.sum.WaitingInbox) == 0 && entry.sum.InboxUnread == "" || entry.sum.Unreadable != "" {
				continue
			}
			path, _, err := home.files.path(entry.id)
			if err != nil {
				t.Fatal(err)
			}
			info, err := statTranscript(path)
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			oldRows, oldErr := home.files.readInboxRestore(context.Background(), entry.id, home.archived)
			oldMS += time.Since(started).Milliseconds()
			started = time.Now()
			newRows, stats, newErr := home.files.readInboxRestoreNewest(context.Background(), entry.id, home.archived, entry.sum)
			newMS += time.Since(started).Milliseconds()
			oldRowsTotal += int64(len(oldRows))
			newRowsTotal += int64(len(newRows))
			oldReads := int64(1)
			if oldErr == nil && !home.archived {
				for _, row := range oldRows {
					if row.replay != nil {
						oldReads++ // the old path strictly parsed the same file to check its tail
						break
					}
				}
			}
			oldBytes += info.Size() * oldReads
			newBytes += stats.bytes
			filesChecked++
			if fmt.Sprint(oldErr) != fmt.Sprint(newErr) || !reflect.DeepEqual(oldRows, newRows) {
				t.Errorf("conversation %s archived=%t: old rows/error differ from chunked rows/error (old_error=%v new_error=%v old_count=%d new_count=%d)",
					entry.id, home.archived, oldErr, newErr, len(oldRows), len(newRows))
			}
		}
		for _, entry := range entries {
			if len(entry.sum.OpenAdmissions) == 0 || entry.sum.Unreadable != "" {
				continue
			}
			path, _, err := home.files.path(entry.id)
			if err != nil {
				t.Fatal(err)
			}
			info, err := statTranscript(path)
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			results, _, oldAdmissions, oldErr := home.files.TerminalResults(context.Background(), entry.id)
			admissionOldMS += time.Since(started).Milliseconds()
			started = time.Now()
			newAdmissions, stats, newErr := home.files.readOpenAdmissionsNewest(context.Background(), entry.id, entry.sum.OpenAdmissions)
			admissionNewMS += time.Since(started).Milliseconds()
			newOpenTotal += int64(len(newAdmissions))
			admissionOldBytes += info.Size()
			admissionNewBytes += stats.bytes
			admissionFiles++
			oldResults := map[string]bool{}
			for _, result := range results {
				oldResults[result.OperationID] = true
			}
			oldOpen := make(map[string]AdmissionLine, len(entry.sum.OpenAdmissions))
			for _, operation := range entry.sum.OpenAdmissions {
				if !oldResults[operation] {
					oldOpen[operation] = oldAdmissions[operation]
				}
			}
			oldOpenTotal += int64(len(oldOpen))
			if fmt.Sprint(oldErr) != fmt.Sprint(newErr) || !reflect.DeepEqual(oldOpen, newAdmissions) {
				t.Errorf("conversation %s archived=%t: old open admissions differ from newest scan (old_error=%v new_error=%v old_count=%d new_count=%d)",
					entry.id, home.archived, oldErr, newErr, len(oldOpen), len(newAdmissions))
			}
		}
	}
	t.Logf("inbox boot copy comparison: files=%d old_rows=%d new_rows=%d old_bytes=%d new_bytes=%d old_ms=%d new_ms=%d", filesChecked, oldRowsTotal, newRowsTotal, oldBytes, newBytes, oldMS, newMS)
	t.Logf("interrupted-turn admission scan comparison: files=%d old_open=%d new_open=%d old_bytes=%d new_bytes=%d old_ms=%d new_ms=%d", admissionFiles, oldOpenTotal, newOpenTotal,
		admissionOldBytes, admissionNewBytes, admissionOldMS, admissionNewMS)
}
