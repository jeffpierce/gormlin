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
		"description": "Saved history selection. Each reply is bounded including its JSON wrapper. Choose a section and follow the returned history.next_cursor. Full specifications and nested accounting records remain retrievable, using UTF-8 JSON fragments if one record exceeds the page budget.",
		"properties": map[string]any{
			"section":   map[string]any{"type": "string", "enum": seam.GoalHistorySections(), "description": "Default all: canonical section order, newest stable source-row IDs first within each section. This is not a cross-source timestamp ordering."},
			"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": seam.GoalHistoryMaxRecords, "description": fmt.Sprintf("Maximum history records per page; default %d. A large record may require multiple fragment pages.", seam.GoalHistoryDefaultRecords)},
			"max_bytes": map[string]any{"type": "integer", "minimum": seam.GoalHistoryMinBytes, "maximum": seam.GoalHistoryMaxBytes, "description": fmt.Sprintf("Maximum serialized owner reply bytes; default %d. This bounds one page, not total accessible history.", seam.GoalHistoryDefaultBytes)},
			"cursor":    map[string]any{"type": "string", "description": "Exact history.next_cursor from the prior page. Keep the same goal_id and section; omit section to inherit it from the cursor. Never put a goal-list cursor here."},
		},
	}
	raw, _ := json.Marshal(history)
	return []byte(strings.Replace(schema, "__GOAL_HISTORY_READ_SCHEMA__", string(raw), 1))
}
