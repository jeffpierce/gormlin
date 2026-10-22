package conversation

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workerRosterCursor struct {
	ParentConversationID seam.OpaqueID `json:"parent_conversation_id"`
	CreatedAt            string        `json:"created_at"`
	WorkOriginID         seam.OpaqueID `json:"work_origin_id"`
}

func parseWorkerRosterCursor(raw string, parent seam.OpaqueID) (workerRosterCursor, error) {
	var cursor workerRosterCursor
	if raw == "" {
		return cursor, nil
	}
	if len(raw) > 2048 {
		return cursor, admissionProtocol("worker_roster_cursor", "The worker roster cursor is invalid.")
	}
	if parent == "" {
		cursor.ParentConversationID = ""
		var ok bool
		var origin string
		cursor.CreatedAt, origin, ok = strings.Cut(raw, "|")
		cursor.WorkOriginID = seam.OpaqueID(origin)
		if !ok || cursor.CreatedAt == "" || cursor.WorkOriginID == "" || strings.Contains(origin, "|") {
			return workerRosterCursor{}, admissionProtocol("worker_roster_cursor", "The worker roster cursor is invalid.")
		}
		return cursor, nil
	}
	if !strings.HasPrefix(raw, "scope1:") {
		return workerRosterCursor{}, admissionProtocol("worker_roster_cursor_scope", "Refresh the child list for this conversation before loading more.")
	}
	body, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, "scope1:"))
	if err != nil || json.Unmarshal(body, &cursor) != nil || cursor.ParentConversationID != parent || cursor.CreatedAt == "" || cursor.WorkOriginID == "" {
		return workerRosterCursor{}, admissionProtocol("worker_roster_cursor_scope", "Refresh the child list for this conversation before loading more.")
	}
	return cursor, nil
}

func makeWorkerRosterCursor(cursor workerRosterCursor) (string, error) {
	if cursor.ParentConversationID == "" {
		return cursor.CreatedAt + "|" + string(cursor.WorkOriginID), nil
	}
	body, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return "scope1:" + base64.RawURLEncoding.EncodeToString(body), nil
}
