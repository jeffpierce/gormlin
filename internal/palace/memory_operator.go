package palace

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) QueryMemories(ctx context.Context, in seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	if s == nil {
		return seam.PalaceMemoryPage{}, memoryError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace memory service is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceMemoryPage{}, err
	}
	if in.Database == "" || !validName(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase ||
		!utf8.ValidString(in.Database) || !utf8.ValidString(in.Text) || len([]byte(in.Text)) > maxMemoryText || in.Offset < 0 || in.Limit < 0 {
		return seam.PalaceMemoryPage{}, memoryError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The memory query is invalid.", "invalid_query")
	}
	archive := in.Archive
	if archive == "" {
		archive = "active"
	}
	if archive != "active" && archive != "archived" && archive != "all" {
		return seam.PalaceMemoryPage{}, memoryError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The memory archive filter is invalid.", "invalid_archive_filter")
	}
	limit := in.Limit
	if limit == 0 {
		limit = 50
	}
	if limit > 100 {
		return seam.PalaceMemoryPage{}, memoryError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The memory query limit is too large.", "query_limit_bound")
	}

	hold := s.lockFor("memory_query", in.Database)
	defer hold.unlock()
	engine, err := s.readExistingEngineLocked(in.Database)
	if err != nil {
		return seam.PalaceMemoryPage{}, s.memoryDatabaseError("", in.Database, "query", 0, err)
	}
	needle := strings.ToLower(in.Text)
	rows := make([]*Memory, 0, len(engine.Memories))
	for _, memory := range engine.Memories {
		if memory == nil || (archive == "active" && memory.IsArchived) || (archive == "archived" && !memory.IsArchived) || !memoryMatches(*memory, needle) {
			continue
		}
		rows = append(rows, memory)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].UpdatedAt.Equal(rows[j].UpdatedAt) {
			return rows[i].ID > rows[j].ID
		}
		return rows[i].UpdatedAt.After(rows[j].UpdatedAt)
	})
	total := len(rows)
	start := in.Offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	out := make([]seam.PalaceMemorySummary, 0, end-start)
	for _, memory := range rows[start:end] {
		out = append(out, seam.PalaceMemorySummary{ID: memory.ID, Subject: memory.Subject, MemoryType: memory.MemoryType,
			UpdatedAt: memory.UpdatedAt.UTC().Format(time.RFC3339Nano), Archived: memory.IsArchived, Foundational: memory.Foundational,
			WrittenBy: s.writtenBy(memoryWriter(*memory))})
	}
	return seam.PalaceMemoryPage{Database: in.Database, Memories: out, Total: total, Offset: in.Offset, Limit: limit}, nil
}

func memoryMatches(memory Memory, needle string) bool {
	if needle == "" {
		return true
	}
	values := []string{memory.Subject, memory.Content, memory.MemoryType}
	values = append(values, memory.Keywords...)
	values = append(values, memory.Tags...)
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), needle) {
			return true
		}
	}
	return false
}

func (s *Store) ReadMemory(ctx context.Context, database string, id int64) (seam.PalaceMemory, error) {
	if s == nil {
		return seam.PalaceMemory{}, memoryError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace memory service is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceMemory{}, err
	}
	if database == "" || !validName(database) || len([]byte(database)) > maxInstructionDatabase || !utf8.ValidString(database) || id < 1 {
		return seam.PalaceMemory{}, memoryError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The memory read is invalid.", "invalid_read")
	}
	hold := s.lockFor("memory_get", database)
	defer hold.unlock()
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return seam.PalaceMemory{}, s.memoryDatabaseError("", database, "get", id, err)
	}
	memory, ok := engine.Memories[id]
	if !ok || memory == nil {
		s.memoryDiagnostic("error", "", database, "get", id, "", "", "rejected", causeMemoryNotFound)
		return seam.PalaceMemory{}, memoryNotFound(database, id)
	}
	return s.memoryToWire(detached(*memory)), nil
}
