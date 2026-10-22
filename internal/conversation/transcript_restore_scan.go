package conversation

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// transcriptRefIndex is the restored ledger's view of the transcript files:
// conversation -> entry -> digest. ok is false for a ledger that predates
// transcript files or never recorded their authority.
type transcriptRefIndex struct {
	ok   bool
	refs map[string]map[string]string
}

func readTranscriptRefIndex(ctx context.Context, db *sql.DB) (transcriptRefIndex, error) {
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table'
		AND name IN ('conversation_transcript_file_refs','conversation_transcript_file_authority')`).Scan(&tables); err != nil {
		return transcriptRefIndex{}, err
	}
	if tables < 2 {
		return transcriptRefIndex{}, nil
	}
	var authority int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversation_transcript_file_authority`).Scan(&authority); err != nil || authority == 0 {
		return transcriptRefIndex{}, err
	}
	rows, err := db.QueryContext(ctx, `SELECT conversation_id,entry_id,digest FROM conversation_transcript_file_refs`)
	if err != nil {
		return transcriptRefIndex{}, err
	}
	defer rows.Close()
	index := transcriptRefIndex{ok: true, refs: make(map[string]map[string]string)}
	for rows.Next() {
		var conversation, entry, digest string
		if err := rows.Scan(&conversation, &entry, &digest); err != nil {
			return transcriptRefIndex{}, err
		}
		if index.refs[conversation] == nil {
			index.refs[conversation] = make(map[string]string)
		}
		index.refs[conversation][entry] = digest
	}
	return index, rows.Err()
}

// transcriptFilePlan is one conversation file and how much of it the
// restored ledger still references.
type transcriptFilePlan struct {
	name, conversationID string
	keep, drop           int
	found                map[string]bool
}

// transcriptFileConversation decodes gen-<hex>.jsonl back to its
// conversation ID; other names are not transcript files.
func transcriptFileConversation(name string) (string, bool) {
	if !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".jsonl") {
		return "", false
	}
	raw, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

// eachReferencedLine walks one transcript file and reports every complete
// line with whether the restored ledger references it (same entry, same
// digest). A torn tail, an unreadable line, a repeat, or an entry the
// ledger does not reference is not kept.
func eachReferencedLine(path, conversationID string, refs map[string]string, visit func(raw []byte, entryID string, keep bool) error) error {
	transcriptID, err := TranscriptID(conversationID)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	seen := make(map[string]bool)
	for {
		raw, readErr := reader.ReadBytes('\n')
		if len(raw) > 0 {
			body := bytes.TrimSuffix(raw, []byte{'\n'})
			var line transcriptFileLine
			keep, entryID := false, ""
			if raw[len(raw)-1] == '\n' && json.Unmarshal(body, &line) == nil && validateTranscriptLine(line, conversationID, transcriptID) == nil {
				entryID = line.EntryID
				keep = !seen[entryID] && refs[entryID] != "" && refs[entryID] == transcriptRef(line).Digest
				seen[entryID] = true
			}
			if err := visit(body, entryID, keep); err != nil {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// planTranscriptFiles classifies every conversation file under root and
// lists the conversations whose referenced entries are missing.
func planTranscriptFiles(root string, index transcriptRefIndex) ([]transcriptFilePlan, []string, int, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, 0, err
	}
	var plans []transcriptFilePlan
	other := 0
	foundBy := make(map[string]map[string]bool)
	for _, entry := range entries {
		conversationID, ok := transcriptFileConversation(entry.Name())
		if entry.IsDir() || !ok {
			other++
			continue
		}
		plan := transcriptFilePlan{name: entry.Name(), conversationID: conversationID, found: make(map[string]bool)}
		refs := index.refs[conversationID]
		err := eachReferencedLine(filepath.Join(root, entry.Name()), conversationID, refs, func(_ []byte, entryID string, keep bool) error {
			if keep {
				plan.keep++
				plan.found[entryID] = true
			} else {
				plan.drop++
			}
			return nil
		})
		if err != nil {
			return nil, nil, 0, fmt.Errorf("read conversation transcript %s: %w", entry.Name(), err)
		}
		foundBy[conversationID] = plan.found
		plans = append(plans, plan)
	}
	var missing []string
	for conversationID, refs := range index.refs {
		found := foundBy[conversationID]
		absent := 0
		for entryID := range refs {
			if !found[entryID] {
				absent++
			}
		}
		if absent > 0 {
			missing = append(missing, fmt.Sprintf("%s (%d of %d entries)", conversationID, absent, len(refs)))
		}
	}
	return plans, missing, other, nil
}
