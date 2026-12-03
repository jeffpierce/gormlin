//go:build palacescale

// Test-only bridge for the Palace scale harness (scale_*_palacescale_test.go,
// package palace_test). It compiles only with -tags palacescale, never into
// the app. Every measured operation goes through the public Store and
// services; this file only grows a seed database from record shapes the real
// API wrote, clones one into another catalogued database, strips vectors to
// make index-run targets, builds a digest-valid browser-answer import, probes
// the Store lock, and reads whether the index service is idle.
package palace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ScaleRow is one synthetic memory the harness adds to a seed database.
type ScaleRow struct {
	MemoryType, Subject, Content string
	Keywords, Tags               []string
	Vector                       []float32
	At                           time.Time
}

// ScaleReplicate appends rows to database by copying, field for field, what
// the real API stored for templateID: the memory (writer stamps, embedding
// model and input scheme), its settled automatic-embedding job, its embedding
// receipt, and its semantic edge. Each row gets its own id, text, vector,
// timestamps, job command and receipt digest. edges are pairs of row indexes.
// The result is checkpointed once through the product's saveSnapshotLocked,
// so the bytes on disk are the product's own encoding.
func ScaleReplicate(s *Store, database string, templateID int64, rows []ScaleRow, edges [][2]int) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return nil, err
	}
	tmpl := engine.Memories[templateID]
	job, jobOK := engine.AutoEmbeds[templateID]
	var receipt *semanticEmbeddingReceipt
	for _, stored := range engine.EmbeddingReceipts {
		if stored.MemoryID == templateID {
			copied := stored
			receipt = &copied
		}
	}
	var edge *Edge
	for _, stored := range engine.OutEdges[templateID] {
		if stored != nil && stored.Class == EdgeClassSemantic {
			edge = stored
		}
	}
	if tmpl == nil || len(tmpl.Vector) == 0 || !jobOK || job.State != "indexed" || receipt == nil || receipt.Writer == nil || edge == nil {
		return nil, errors.New("scale template incomplete: save, auto-embed and link it through the real API first")
	}
	// The rows go on a copy-on-write candidate; the published engine is never written.
	engine = cloneSnapshot(engine)
	s.engines[database] = engine
	ids := make([]int64, len(rows))
	for i, row := range rows {
		id, err := allocateMemoryID(engine)
		if err != nil {
			return nil, err
		}
		memory := detached(*tmpl)
		memory.ID, memory.CreatedAt, memory.UpdatedAt = id, row.At, row.At
		memory.MemoryType, memory.Subject, memory.Content = row.MemoryType, row.Subject, row.Content
		memory.Keywords, memory.Tags = cloneMemoryStrings(row.Keywords), cloneMemoryStrings(row.Tags)
		memory.Vector = append([]float32(nil), row.Vector...)
		engine.Memories[id] = &memory
		ids[i] = id
		updated := row.At.UTC().Format(time.RFC3339Nano)
		command := autoEmbedCommandID(database, id, updated)
		engine.AutoEmbeds[id] = autoEmbedJob{UpdatedAt: updated, CommandID: command, State: "indexed"}
		input := row.Subject + "\n" + row.Content
		sum := sha256.Sum256([]byte(input))
		writer := *receipt.Writer
		writer.OperationID = command
		next := *receipt
		next.CommandID, next.MemoryID, next.SourceUpdatedAt = command, id, updated
		next.InputSHA256, next.InputBytes = hex.EncodeToString(sum[:]), len(input)
		next.SavedAt, next.Writer = row.At.Add(time.Second).UTC().Format(time.RFC3339Nano), &writer
		engine.EmbeddingReceipts[receiptKeyFor(next.Writer, command)] = next
	}
	for _, pair := range edges {
		row := *edge
		row.SourceID, row.TargetID = ids[pair[0]], ids[pair[1]]
		if edge.AuthoredBy != nil {
			author := *edge.AuthoredBy
			row.AuthoredBy = &author
		}
		engine.OutEdges[row.SourceID] = append(engine.OutEdges[row.SourceID], &row)
		engine.InEdges[row.TargetID] = append(engine.InEdges[row.TargetID], &row)
		engine.GraphRevision++
	}
	return ids, s.saveSnapshotLocked(database)
}

// ScaleStripVectors clears the vectors of ids, as a memory saved before
// automatic embedding existed would be, so an index run in mode "missing"
// targets exactly them. Harness setup only; it is never timed.
func ScaleStripVectors(s *Store, database string, ids []int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return err
	}
	candidate := cloneSnapshot(engine) // the published engine is never written
	for _, id := range ids {
		stored := candidate.Memories[id]
		if stored == nil {
			return fmt.Errorf("scale strip: memory %d missing", id)
		}
		memory := *stored
		memory.Vector = nil
		memory.EmbedModel, memory.EmbedModelVersion, memory.EmbedModelDigest = "", "", ""
		candidate.Memories[id] = &memory
		delete(candidate.AutoEmbeds, id)
	}
	s.engines[database] = candidate
	return s.saveSnapshotLocked(database)
}

// ScaleCloneDatabase gives the catalogued, empty database to a copy of
// from's records, checkpointed with the product's own writer: the harness's
// way to a Palace of several full-size databases (close_multi). Setup only.
func ScaleCloneDatabase(s *Store, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(from)
	if err != nil {
		return err
	}
	target, err := s.readExistingEngineLocked(to)
	if err != nil {
		return err
	}
	// The records are from's; the journal identity stays to's own, or the
	// product's checkpoint identity check refuses the clone.
	candidate := cloneSnapshot(engine)
	candidate.Name = to
	candidate.PersistenceLineageID, candidate.AppliedWALSequence = target.PersistenceLineageID, target.AppliedWALSequence
	s.engines[to] = candidate
	return s.saveSnapshotLocked(to)
}

// ScaleAnswerImport is a valid browser-answer import for the given source
// identity, with the digests the browser route computes.
func ScaleAnswerImport(principal, conversation, operation, message, content, url string) seam.PalaceAnswerImport {
	in := seam.PalaceAnswerImport{Source: seam.RetainedAnswerSource{PrincipalID: principal, ConversationID: conversation,
		OperationID: operation, MessageID: message}, Subject: browserAnswerSubject, Content: content, ObservedURL: url}
	in.SourceKey, in.PayloadDigest = answerSourceKey(in.Source), answerPayloadDigest(in)
	return in
}

// ScaleLoaded reports how many databases have a loaded engine and how many
// are catalogued: what a Close finds already open.
func ScaleLoaded(s *Store) (loaded, catalogued int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, engine := range s.engines {
		if engine != nil {
			loaded++
		}
	}
	return loaded, len(s.catalog)
}

// ScaleCounts reports the memories and stored edge rows of database.
func ScaleCounts(s *Store, database string) (memories, edges int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return 0, 0, err
	}
	for _, rows := range engine.OutEdges {
		edges += len(rows)
	}
	return len(engine.Memories), edges, nil
}

// ScaleLockWait takes and releases the Store lock exclusively and returns how
// long the acquisition waited: the harness's probe of how long another
// operation held s.mu. Any caller that writes waits exactly this long.
func ScaleLockWait(s *Store) time.Duration {
	started := time.Now()
	s.mu.Lock()
	waited := time.Since(started)
	s.mu.Unlock()
	return waited
}

// ScaleIndexIdle reports that no automatic-embedding worker and no index run
// is active on the service. It reads only the service's own mutex.
func ScaleIndexIdle(s *IndexService) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.autoActive) == 0 && len(s.active) == 0
}
