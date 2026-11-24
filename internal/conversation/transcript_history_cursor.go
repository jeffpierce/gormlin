package conversation

import (
	"encoding/base64"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Its anchor is a complete line in the observed transcript prefix. Appends
// after it do not stale the cursor. The attachment belongs to this process.
type historyCursor struct {
	AttachmentID  seam.OpaqueID `json:"a"`
	TranscriptID  string        `json:"t"`
	SnapshotLine  int           `json:"s"`
	SnapshotEntry string        `json:"e"`
	BeforeLine    int           `json:"b"`
}

func newHistoryCursor(attachment seam.OpaqueID, transcriptID string, lines []transcriptFileLine) historyCursor {
	out := historyCursor{AttachmentID: attachment, TranscriptID: transcriptID, SnapshotLine: len(lines), BeforeLine: len(lines) + 1}
	if len(lines) != 0 {
		out.SnapshotEntry = lines[len(lines)-1].EntryID
	}
	return out
}

func (c historyCursor) matches(attachment seam.OpaqueID, transcriptID string, lines []transcriptFileLine) bool {
	return c.AttachmentID == attachment && c.TranscriptID == transcriptID &&
		c.SnapshotLine > 0 && c.SnapshotLine <= len(lines) && lines[c.SnapshotLine-1].EntryID == c.SnapshotEntry
}

func (c historyCursor) encode() (string, error) {
	if c.BeforeLine == 0 {
		return "", nil
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

func decodeHistoryCursor(raw string) (historyCursor, error) {
	invalid := func() (historyCursor, error) {
		return historyCursor{}, journalError(seam.CodeProtocolUnqualified, "history_cursor_invalid", "The saved history position could not be read. Refresh this conversation to try again.")
	}
	if len(raw) == 0 || len(raw) > 2048 {
		return invalid()
	}
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return invalid()
	}
	var c historyCursor
	if err := json.Unmarshal(payload, &c); err != nil || c.AttachmentID == "" || c.TranscriptID == "" ||
		c.SnapshotEntry == "" || c.BeforeLine < 1 || c.BeforeLine > c.SnapshotLine {
		return invalid()
	}
	return c, nil
}

func historyCursorStale() error {
	return journalError(seam.CodeAttachmentStale, "history_cursor_stale", "The saved history position has expired. Refresh this conversation to try again.")
}
