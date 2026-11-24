package palace

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const indexRecoveryPageMax = 20

type indexRecoveryEntry struct {
	key string
	row seam.PalaceIndexRecordedCommand
}

// ReadRecordedIndexCommands lists only exact saved records for one selected
// run. The bounded page is selected while scanning; the complete map is never
// copied or sorted. The fingerprint fences later pages against record changes.
func (s *IndexService) ReadRecordedIndexCommands(ctx context.Context, in seam.PalaceIndexRecoveryQuery) (seam.PalaceIndexRecoveryPage, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexRecoveryPage{}, err
	}
	if err := validateIndexRecoveryTarget(in.Database, in.RunID); err != nil {
		return seam.PalaceIndexRecoveryPage{}, err
	}
	if in.Limit < 0 || in.Limit > indexRecoveryPageMax || len(in.Cursor) > 512 || len(in.SnapshotToken) > 64 || ((in.Cursor == "") != (in.SnapshotToken == "")) {
		return seam.PalaceIndexRecoveryPage{}, indexRecoveryInvalid("The saved-command page request is invalid.")
	}
	limit := in.Limit
	if limit == 0 {
		limit = indexRecoveryPageMax
	}
	after := ""
	if in.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		if err != nil || len(b) == 0 || len(b) > 256 {
			return seam.PalaceIndexRecoveryPage{}, indexRecoveryInvalid("The saved-command cursor is invalid.")
		}
		after = string(b)
	}
	if s == nil || s.store == nil {
		return seam.PalaceIndexRecoveryPage{}, indexRecoveryUnavailable("store_unavailable")
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		return seam.PalaceIndexRecoveryPage{}, indexRecoveryUnavailable("snapshot_unavailable")
	}
	run, ok := engine.IndexRuns[in.RunID]
	if !ok || run.RunID != in.RunID || run.Database != in.Database {
		return seam.PalaceIndexRecoveryPage{}, indexRecoveryUnavailable("run_not_found")
	}
	entries := make([]indexRecoveryEntry, 0, limit+1)
	var digest [32]byte
	count := 0
	add := func(key string, row seam.PalaceIndexRecordedCommand) {
		raw, _ := json.Marshal(row)
		h := sha256.Sum256(raw)
		for i := range digest {
			digest[i] ^= h[i]
		}
		count++
		if key <= after {
			return
		}
		pos := sort.Search(len(entries), func(i int) bool { return entries[i].key >= key })
		if pos >= limit+1 {
			return
		}
		entries = append(entries, indexRecoveryEntry{})
		copy(entries[pos+1:], entries[pos:])
		entries[pos] = indexRecoveryEntry{key, row}
		if len(entries) > limit+1 {
			entries = entries[:limit+1]
		}
	}
	if run.CommandID != "" {
		start := seam.PalaceIndexStart{CommandID: run.CommandID, Database: run.Database, Archive: seam.PalaceArchive(run.Archive), Mode: seam.PalaceIndexMode(run.Mode)}
		if err := validIndexStart(start); err != nil {
			return seam.PalaceIndexRecoveryPage{}, indexRecoveryUnavailable("invalid_saved_start")
		}
		add("s\x00"+start.CommandID, seam.PalaceIndexRecordedCommand{RunID: in.RunID, Start: &start})
	}
	for key, saved := range engine.IndexControlReplay {
		if err := memoryContext(ctx); err != nil {
			return seam.PalaceIndexRecoveryPage{}, err
		}
		if saved.RunID != in.RunID {
			continue
		}
		control := seam.PalaceIndexControl{CommandID: indexControlCommandID(key, saved), Database: saved.Database, RunID: saved.RunID, ExpectedAttempt: saved.ExpectedAttempt, Action: seam.PalaceIndexAction(saved.Action)}
		if saved.Database != in.Database || saved.AppliedAttempt < 1 || validIndexControl(control) != nil {
			return seam.PalaceIndexRecoveryPage{}, indexRecoveryUnavailable("invalid_saved_control")
		}
		add(indexRecoveryControlOrder(control.CommandID, key), seam.PalaceIndexRecordedCommand{RunID: in.RunID, Control: &control, AppliedAttempt: saved.AppliedAttempt})
	}
	// Older runs may lack a reconstructible Start identity; absence is not
	// evidence that no command was ever issued.
	legacy := len(engine.IndexReceipts) != 0 || run.CommandID == ""
	tokenRaw, _ := json.Marshal(struct {
		Database, RunID, Hash string
		Count                 int
		Legacy                bool
	}{in.Database, in.RunID, hex.EncodeToString(digest[:]), count, legacy})
	tokenHash := sha256.Sum256(tokenRaw)
	token := hex.EncodeToString(tokenHash[:])
	if in.SnapshotToken != "" && in.SnapshotToken != token {
		return seam.PalaceIndexRecoveryPage{}, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryAfterUserAction, "Saved index commands changed. Reload the list.", "index_recovery_page_changed")
	}
	page := seam.PalaceIndexRecoveryPage{Database: in.Database, RunID: in.RunID, SnapshotToken: token, Records: make([]seam.PalaceIndexRecordedCommand, 0, limit), LegacyRecordsPresent: legacy}
	for i, entry := range entries {
		if i == limit {
			page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(entries[i-1].key))
			break
		}
		page.Records = append(page.Records, entry.row)
	}
	return page, nil
}

// indexRecoveryControlOrder orders saved controls by command_id. Two callers
// may each have sent one command_id, so a short digest of the record's own key
// keeps both rows distinct while the cursor stays bounded.
func indexRecoveryControlOrder(commandID, key string) string {
	sum := sha256.Sum256([]byte(key))
	return "c\x00" + commandID + "\x00" + hex.EncodeToString(sum[:8])
}

func validateIndexRecoveryTarget(database, runID string) error {
	if err := validIndexStart(seam.PalaceIndexStart{CommandID: "query", Database: database}); err != nil || strings.TrimSpace(runID) == "" || len([]byte(runID)) > maxMemoryCommandID || !utf8.ValidString(runID) {
		return indexRecoveryInvalid("Select a valid database and exact run ID.")
	}
	return nil
}

func indexRecoveryInvalid(message string) error {
	return indexError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, message, "index_recovery_invalid")
}
func indexRecoveryUnavailable(cause string) error {
	return indexError(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The selected saved index run or its records are unavailable.", cause)
}
