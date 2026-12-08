package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Its anchor is a complete line in the observed transcript prefix. Appends
// after it do not stale the cursor. The attachment belongs to this process.
type historyCursor struct {
	AttachmentID   seam.OpaqueID     `json:"a"`
	TranscriptID   string            `json:"t"`
	SnapshotLine   int               `json:"s"`
	SnapshotEntry  string            `json:"e"`
	BeforeLine     int               `json:"b"`
	BeforeGroup    int               `json:"g"`
	SnapshotGroups int               `json:"n"`
	SnapshotDigest [sha256.Size]byte `json:"d"`
	Incarnation    [sha256.Size]byte `json:"i"`
}

func historyIncarnation(id transcriptIndexIdentity) [sha256.Size]byte {
	// JSON for this fixed-field struct cannot fail.
	data, _ := json.Marshal(id)
	return sha256.Sum256(data)
}

func (r *historyIndexRead) validateCursor(ctx context.Context, c historyCursor, attachment seam.OpaqueID) error {
	binding := r.snapshot.Binding
	if c.AttachmentID != attachment || c.TranscriptID != binding.Identity.TranscriptID ||
		c.Incarnation != historyIncarnation(binding.Identity) || c.SnapshotLine > binding.LastOrdinal ||
		c.SnapshotGroups > r.root.Groups {
		return historyCursorStale()
	}
	anchor, found, err := r.locate(ctx, c.SnapshotEntry)
	if err != nil {
		return err
	}
	if !found || anchor.Ordinal != c.SnapshotLine || anchor.SHA256 != c.SnapshotDigest {
		return historyCursorStale()
	}
	return nil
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
		c.SnapshotEntry == "" || c.BeforeLine < 1 || c.BeforeLine > c.SnapshotLine ||
		c.BeforeGroup < 0 || c.BeforeGroup > c.SnapshotGroups || c.SnapshotGroups > c.SnapshotLine {
		return invalid()
	}
	return c, nil
}

func historyCursorStale() error {
	return journalError(seam.CodeAttachmentStale, "history_cursor_stale", "The saved history position has expired. Refresh this conversation to try again.")
}
