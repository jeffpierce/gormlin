package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// convertOldShapeAgentDef rewrites, once, an agent_def written before
// 2026-10-27 into the shape agent_def decodes. The old shape names its soul
// and role as agents entries in "persona:" and "role:" blocks and carries the
// instructions text inline; the new one names soul, role and
// agent_instructions entries by number. Soul and role keep their entries, the
// instructions text moves unchanged to its own agent_instructions entry, and
// every other line is kept; only the digests go, which nothing reads. An
// entry it cannot convert is left untouched and logged with the cause.
func convertOldShapeAgentDef(ctx context.Context, palace *palacestore.Store, entry palacestore.Memory, log *slog.Logger) {
	kept, refs, instructions, old, err := parseOldShapeAgentDef(entry.Content)
	if !old {
		return
	}
	if err != nil {
		log.Warn("old-shape agent_def not converted", "module", "agents", "agent_def_entry", entry.ID, "standing_agent_id", entry.Subject, "error", err.Error())
		return
	}
	body := kept
	for _, key := range []string{"persona", "role"} {
		if n, ok := refs[key]; ok {
			name := key
			if key == "persona" {
				name = "soul"
			}
			body = append(body, fmt.Sprintf("%s: %d", name, n))
		}
	}
	instructionsEntry := int64(0)
	if strings.TrimSpace(instructions) != "" {
		saved, err := palace.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{MemoryType: "agent_instructions",
			Subject: entry.Subject + " agent_instructions", Content: instructions})
		if err != nil {
			log.Warn("old-shape agent_def not converted", "module", "agents", "agent_def_entry", entry.ID, "standing_agent_id", entry.Subject, "error", err.Error())
			return
		}
		instructionsEntry = saved.ID
		body = append(body, fmt.Sprintf("agent_instructions: %d", saved.ID))
	}
	if _, err := palace.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{ID: entry.ID, MemoryType: "agent_def",
		Subject: entry.Subject, Content: strings.Join(body, "\n") + "\n"}); err != nil {
		log.Warn("old-shape agent_def not converted", "module", "agents", "agent_def_entry", entry.ID, "standing_agent_id", entry.Subject, "error", err.Error())
		return
	}
	log.Info("old-shape agent_def converted", "module", "agents", "receipt", true, "agent_def_entry", entry.ID,
		"standing_agent_id", entry.Subject, "soul_entry", refs["persona"], "role_entry", refs["role"],
		"agent_instructions_entry", instructionsEntry, "instruction_bytes", len(instructions))
}

// parseOldShapeAgentDef splits an old-shape agent_def. old is false when the
// content has neither a persona block nor inline instructions.
func parseOldShapeAgentDef(content string) (kept []string, refs map[string]int64, instructions string, old bool, err error) {
	refs = map[string]int64{}
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		key, value, _ := strings.Cut(line, ":")
		switch {
		case key == "persona" || key == "role":
			if key == "role" && strings.TrimSpace(value) != "" {
				kept = append(kept, line) // already an entry number
				continue
			}
			old = true
			database, id := "", int64(0)
			for i+1 < len(lines) && strings.HasPrefix(lines[i+1], " ") {
				i++
				k, v, _ := strings.Cut(strings.TrimSpace(lines[i]), ":")
				switch strings.TrimSpace(k) {
				case "database":
					database = strings.Trim(strings.TrimSpace(v), `"`)
				case "memory_id":
					id, err = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				}
			}
			if err != nil || id <= 0 || database != palacestore.AgentsDatabase {
				return nil, nil, "", true, fmt.Errorf("%s names entry %d in database %q; only agents entries can be named", key, id, database)
			}
			refs[key] = id
		case key == "instructions":
			old = true
			if err := json.Unmarshal([]byte(strings.TrimSpace(value)), &instructions); err != nil {
				return nil, nil, "", true, fmt.Errorf("instructions is not one quoted string: %w", err)
			}
		default:
			kept = append(kept, line)
		}
	}
	return kept, refs, instructions, old, nil
}
