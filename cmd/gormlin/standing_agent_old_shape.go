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
// instructions text moves unchanged to its own agent_instructions entry, every
// top-level line is kept, and the entry keeps its keywords, tags and
// foundational flag. The indented lines of the persona and role blocks other
// than database and memory_id (the digests, which nothing reads) go. An entry
// it cannot convert is left untouched and logged with the cause.
//
// Every agent_def leaves one receipt per boot naming its shape and what boot
// did (converted, current, or not converted with the cause), so a missed
// conversion and one that was never needed read differently in the log.
func convertOldShapeAgentDef(ctx context.Context, palace *palacestore.Store, entry palacestore.Memory, log *slog.Logger) {
	kept, refs, instructions, old, err := parseOldShapeAgentDef(entry.Content)
	if !old {
		log.Info("agent_def already current", "module", "agents", "receipt", true, "agent_def_entry", entry.ID,
			"standing_agent_id", entry.Subject, "shape", "current", "action", "none")
		return
	}
	if err != nil {
		notConverted(log, entry, err)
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
			notConverted(log, entry, err)
			return
		}
		instructionsEntry = saved.ID
		body = append(body, fmt.Sprintf("agent_instructions: %d", saved.ID))
	}
	if _, err := palace.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{ID: entry.ID, MemoryType: "agent_def",
		Subject: entry.Subject, Content: strings.Join(body, "\n") + "\n",
		Keywords: entry.Keywords, Tags: entry.Tags, Foundational: entry.Foundational}); err != nil {
		notConverted(log, entry, err)
		return
	}
	log.Info("old-shape agent_def converted", "module", "agents", "receipt", true, "agent_def_entry", entry.ID,
		"standing_agent_id", entry.Subject, "shape", "old", "action", "converted", "soul_entry", refs["persona"], "role_entry", refs["role"],
		"agent_instructions_entry", instructionsEntry, "instruction_bytes", len(instructions))
}

// convertOldShapeAgentDefs converts every agent's agent_def, not only the
// default agent's.
func convertOldShapeAgentDefs(ctx context.Context, palace *palacestore.Store, log *slog.Logger) {
	defs, err := palace.AllAgentDefEntries(ctx)
	if err != nil {
		log.Warn("agent_defs unreadable; old-shape conversion skipped", "module", "agents", "receipt", true, "error", err.Error())
		return
	}
	for _, entry := range defs {
		convertOldShapeAgentDef(ctx, palace, entry, log)
	}
}

func notConverted(log *slog.Logger, entry palacestore.Memory, err error) {
	log.Warn("old-shape agent_def not converted", "module", "agents", "receipt", true, "agent_def_entry", entry.ID,
		"standing_agent_id", entry.Subject, "shape", "old", "action", "not_converted", "error", err.Error())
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
