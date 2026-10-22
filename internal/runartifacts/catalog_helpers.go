package runartifacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func jsonUnmarshalBounded(raw string, target any) error {
	if len(raw) > 256<<10 {
		return errors.New("run artifact snapshot entry exceeds bound")
	}
	return json.Unmarshal([]byte(raw), target)
}

func (s *Store) readOpenReceipts(ctx context.Context, tx *ledger.WriteTx, run seam.OpaqueID, principal string, out *catalogSnapshot) error {
	rows, err := tx.Query(ctx, `SELECT command_id,receipt_json FROM run_artifact_open_commands WHERE principal_id=? AND run_id=? ORDER BY created_at,command_id`, principal, string(run))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		var receipt seam.RunArtifactsOpenReceipt
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		if jsonUnmarshalBounded(raw, &receipt) != nil || string(receipt.CommandID) != id {
			return artifactError("open_receipt_corrupt", "A retained artifact action receipt is invalid.")
		}
		if receipt.State == "launching" {
			receipt = uncertainReceipt(receipt)
		}
		out.OpenReceipts = append(out.OpenReceipts, receipt)
	}
	return rows.Err()
}

func encodeCursor(offset int) string {
	return strconv.Itoa(offset)
}
func decodeCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(cursor)
	if err != nil || value < 0 || strconv.Itoa(value) != cursor {
		return 0, errors.New("non-canonical artifact page offset")
	}
	return value, nil
}
func intPtr(v int) *int { return &v }
func nullableInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}
func nullableIntPointer(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}
func countGroup(files []seam.RunArtifactFile, group seam.RunArtifactGroup) int {
	n := 0
	for _, f := range files {
		if f.Group == group {
			n++
		}
	}
	return n
}
func sourceSetState(id seam.OpaqueID) string {
	if id == "" {
		return "empty"
	}
	return "available"
}
func sourceSetDigest(files []seam.RunArtifactFile) string {
	items := make([]any, 0)
	for _, f := range files {
		if f.Group == seam.RunArtifactUncommitted {
			items = append(items, struct {
				Location, Path string
				Sources        []seam.RunArtifactSourceRef
			}{f.LocationID, f.Path, f.Sources})
		}
	}
	raw, _ := json.Marshal(items)
	return digest(raw)
}
func logicalArtifactID(location, path string) seam.OpaqueID {
	return seam.OpaqueID(digest([]byte(location + "\x00" + path)))
}
func fileKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".c", ".h", ".cpp", ".java", ".css", ".html", ".json", ".yaml", ".yml":
		return "code"
	case ".md", ".txt", ".pdf", ".docx":
		return "document"
	default:
		return "document"
	}
}
func shortCommit(value string) string {
	if len(value) > 12 {
		return value[:12]
	}
	return value
}
func sourceRef(id seam.OpaqueID, kind string, pub, task, attempt seam.OpaqueID, rev int64, at string) seam.RunArtifactSourceRef {
	observed, _ := time.Parse(time.RFC3339Nano, at)
	return seam.RunArtifactSourceRef{SourceID: id, SourceKind: kind, Publication: pub, TaskID: task, AttemptID: attempt, Revision: rev, ObservedAt: observed}
}

func fileMembershipIncomplete(issues []seam.RunArtifactIssue, sources ...string) bool {
	for _, issue := range issues {
		if !oneOf(issue.Source, sources...) {
			continue
		}
		switch issue.Code {
		case "source_read_failed", "current_state_unobserved", "commit_association_unobserved", "landing_receipt_unavailable", "repository_landing_unavailable":
			return true
		}
	}
	return false
}

func resourceReadIncomplete(issues []seam.RunArtifactIssue, sources ...string) bool {
	for _, issue := range issues {
		if issue.Code == "source_read_failed" && oneOf(issue.Source, sources...) {
			return true
		}
	}
	return false
}

func uncommittedMembershipIncomplete(issues []seam.RunArtifactIssue) bool {
	for _, issue := range issues {
		if !oneOf(issue.Source, "publications", "review") {
			continue
		}
		switch issue.Code {
		case "source_read_failed", "current_state_unobserved", "landing_receipt_unavailable", "repository_landing_unavailable":
			return true
		}
	}
	return false
}

func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}
