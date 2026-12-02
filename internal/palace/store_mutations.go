package palace

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Set(ctx context.Context, database string, input seam.PalaceMemory) (seam.PalaceMemory, error) {
	writer := s.writerStamp(ctx, "Set")
	s.mu.Lock()
	defer s.mu.Unlock()
	if database == "" {
		database = s.defaultDB
	}
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return seam.PalaceMemory{}, err
	}
	c := s.shareLocked("memory_set", database, engine)
	candidate := c.next
	now := time.Now().UTC()
	var memory Memory
	if input.ID == 0 {
		id, allocErr := allocateMemoryID(candidate)
		if allocErr != nil {
			return seam.PalaceMemory{}, allocErr
		}
		memory = Memory{ID: id, CreatedAt: now, MemoryType: input.MemoryType, Subject: input.Subject, Content: input.Content,
			Keywords: append([]string(nil), input.Keywords...), Tags: append([]string(nil), input.Tags...), Foundational: input.Foundational, IsArchived: input.Archived,
			CreatedBy: stampPtr(writer)}
	} else {
		current := candidate.Memories[input.ID]
		if current == nil {
			return seam.PalaceMemory{}, fmt.Errorf("palace: memory %d not found", input.ID)
		}
		memory = detached(*current)
		textChanged := memory.Subject != input.Subject || memory.Content != input.Content
		memory.MemoryType, memory.Subject, memory.Content = input.MemoryType, input.Subject, input.Content
		memory.Keywords, memory.Tags = append([]string(nil), input.Keywords...), append([]string(nil), input.Tags...)
		memory.Foundational, memory.IsArchived = input.Foundational, input.Archived
		if textChanged {
			memory.Vector = nil
			memory.EmbedModel, memory.EmbedModelVersion, memory.EmbedModelDigest = "", "", ""
		}
	}
	memory.UpdatedAt, memory.UpdatedBy = now, stampPtr(writer)
	if err := s.guardAgentsWrite(writer, database, engine.Memories[memory.ID], memory); err != nil {
		return seam.PalaceMemory{}, err
	}
	if err := s.guardAgentDefUnique(writer, database, engine.Memories, engine.Memories[memory.ID], memory); err != nil {
		return seam.PalaceMemory{}, err
	}
	c.memories()[memory.ID] = &memory
	// Citation edges follow this write like a MutateMemory save
	// (citation_edges_write.go); the INFO receipt is the only record here.
	cite, citeFrame, err := s.stageCitationEdgesLocked(database, engine, candidate, memory.ID, now, writer, c.edges)
	if err != nil {
		return seam.PalaceMemory{}, err
	}
	if err := s.appendMemoryJournalLocked(database, engine, candidate, journalFrame{Action: "save", Memory: memory, CitationEdges: citeFrame}); err != nil {
		return seam.PalaceMemory{}, err
	}
	s.writerDecision("memory_set", database, "", writer)
	s.settleCitationEdgesLocked("", "set", cite, writer, now)
	return s.memoryToWire(memory), nil
}

func (s *Store) Get(_ context.Context, database string, id int64) (Memory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if database == "" {
		database = s.defaultDB
	}
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return Memory{}, err
	}
	memory, ok := engine.Memories[id]
	if !ok || memory == nil {
		return Memory{}, fmt.Errorf("palace: memory %d not found", id)
	}
	return detached(*memory), nil
}

func (s *Store) Delete(ctx context.Context, database string, id int64) error {
	writer := s.writerStamp(ctx, "Delete")
	s.mu.Lock()
	defer s.mu.Unlock()
	if database == "" {
		database = s.defaultDB
	}
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return err
	}
	if _, ok := engine.Memories[id]; !ok || engine.Memories[id] == nil {
		return fmt.Errorf("palace: memory %d not found", id)
	}
	deleted := detached(*engine.Memories[id])
	c := s.shareLocked("memory_delete", database, engine)
	candidate := c.next
	incident := countIncidentGraphRowsBoth(candidate, id)
	var next uint64
	if incident > 0 {
		var err error
		next, err = nextGraphRevision(candidate)
		if err != nil {
			return err
		}
	}
	c.edges() // deleteMemoryEdges rewrites every bucket
	deleteMemoryEdges(candidate, id)
	if incident > 0 {
		candidate.GraphRevision = next
	}
	delete(c.memories(), id)
	cite, _, err := s.stageCitationEdgesLocked(database, engine, candidate, id, time.Now().UTC(), writer, c.edges)
	if err != nil {
		return err
	}
	if err := s.appendMemoryJournalLocked(database, engine, candidate, journalFrame{Action: "delete", Memory: deleted}); err != nil {
		return err
	}
	// This path keeps no receipt; the log line is the record of who deleted.
	s.writerDecision("memory_delete", database, "", writer)
	s.settleCitationEdgesLocked("", "delete", cite, writer, time.Now().UTC())
	return nil
}

func deleteMemoryEdges(engine *snapshotData, id int64) {
	delete(engine.OutEdges, id)
	delete(engine.InEdges, id)
	for source, edges := range engine.OutEdges {
		engine.OutEdges[source] = filterEdges(edges, id, false)
	}
	for target, edges := range engine.InEdges {
		engine.InEdges[target] = filterEdges(edges, id, true)
	}
}

// filterEdges returns edges without nil rows and the rows that reach id. It
// never writes into edges, which may be a published engine's (copy-on-write):
// an unchanged slice is returned as it is, a changed one is a new slice.
func filterEdges(edges []*Edge, id int64, target bool) []*Edge {
	var out []*Edge
	for i, edge := range edges {
		if edge == nil || (target && edge.SourceID == id) || (!target && edge.TargetID == id) {
			if out == nil {
				out = append(make([]*Edge, 0, len(edges)-1), edges[:i]...)
			}
			continue
		}
		if out != nil {
			out = append(out, edge)
		}
	}
	if out == nil {
		return edges
	}
	return out
}

func (s *Store) SetDefault(_ context.Context, database string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.catalog[database]; !ok {
		return fmt.Errorf("palace: database %q not found", database)
	}
	s.defaultDB = database
	return s.saveCatalogLocked()
}
