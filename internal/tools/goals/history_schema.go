package goals

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func goalReadSchema() []byte {
	history := map[string]any{
		"type": "object", "additionalProperties": false,
		"description": "Saved history paging. Pick a section and follow history.next_cursor until complete; a record too large for one page arrives as JSON fragments.",
		"properties": map[string]any{
			"section":   map[string]any{"type": "string", "enum": seam.GoalHistorySections(), "description": "Default all: every section in a fixed order, newest first within each."},
			"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": seam.GoalHistoryMaxRecords, "description": fmt.Sprintf("History records per page; default %d.", seam.GoalHistoryDefaultRecords)},
			"max_bytes": map[string]any{"type": "integer", "minimum": seam.GoalHistoryMinBytes, "maximum": seam.GoalHistoryMaxBytes, "description": fmt.Sprintf("Maximum reply bytes per page; default %d.", seam.GoalHistoryDefaultBytes)},
			"cursor":    map[string]any{"type": "string", "description": "history.next_cursor from the previous page, with the same goal_id; section may be omitted. Not the goal-list cursor."},
		},
	}
	raw, _ := json.Marshal(history)
	return []byte(strings.Replace(schema, "__GOAL_HISTORY_READ_SCHEMA__", string(raw), 1))
}
