package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxMemoryCommandID = 128
	maxMemoryText      = 1024
	maxMemoryType      = 128
	maxMemoryList      = 100
	maxMemoryListItem  = 256
)

type memoryMutationRequest struct {
	CommandID, Database, Action, ExpectedUpdatedAt string
	Memory                                         seam.PalaceMemory
}

func ensureSnapshotMaps(snap *snapshotData) {
	if snap.Memories == nil {
		snap.Memories = map[int64]*Memory{}
	}
	if snap.NextID < 1 {
		snap.NextID = 1
	}
	if snap.OutEdges == nil {
		snap.OutEdges = map[int64][]*Edge{}
	}
	if snap.InEdges == nil {
		snap.InEdges = map[int64][]*Edge{}
	}
	if snap.BrowserImports == nil {
		snap.BrowserImports = map[string]browserAnswerImport{}
	}
	if snap.InstructionSnapshots == nil {
		snap.InstructionSnapshots = map[string]instructionSnapshot{}
	}
	if snap.MemoryReceipts == nil {
		snap.MemoryReceipts = map[string]memoryMutationReceipt{}
	}
	if snap.EmbeddingReceipts == nil {
		snap.EmbeddingReceipts = map[string]semanticEmbeddingReceipt{}
	}
	if snap.AutoEmbeds == nil {
		snap.AutoEmbeds = map[int64]autoEmbedJob{}
	}
	if snap.IndexRuns == nil {
		snap.IndexRuns = map[string]indexRun{}
	}
	if snap.IndexReceipts == nil {
		snap.IndexReceipts = map[string]indexCommandReceipt{}
	}
	if snap.GraphReceipts == nil {
		snap.GraphReceipts = map[string]graphMutationReceipt{}
	}
	// MaintenanceReceipts is initialised on the same compatibility path as the
	// four receipt maps above it, because palace-projection-seam.v1.md requires
	// the map be "preserved by every clone and compatibility path like the
	// memory, embedding, index and graph receipt maps beside it" (ruling 42).
	// A snapshot written before the field existed decodes with none; this makes
	// none an empty map, never a backfilled receipt.
	if snap.MaintenanceReceipts == nil {
		snap.MaintenanceReceipts = map[string]maintenanceReceipt{}
	}
}

// memoryRequestDigest hashes the request only. Stamps are output provenance:
// the Memory input's WrittenBy is dropped, so a retry under another model or a
// request that smuggles a written_by hashes (and behaves) the same.
func memoryRequestDigest(in seam.PalaceMemoryMutation) string {
	in.Memory.WrittenBy = nil
	raw, _ := json.Marshal(memoryMutationRequest{in.CommandID, in.Database, in.Action, in.ExpectedUpdatedAt, in.Memory})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func memoryError(code seam.Code, phase seam.Phase, retry seam.Retryability, message, cause string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

func (s *Store) memoryDiagnostic(level, commandID, database, action string, id int64, observed, result, outcome, cause string) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "receipt", true, "command_id", commandID, "database", database, "action", action, "memory_id", id,
		"observed_version", observed, "result_version", result, "outcome", outcome, "cause", cause}
	if level == "error" {
		s.log.Warn("palace memory mutation", args...)
	} else {
		s.log.Info("palace memory mutation", args...)
	}
}

func validateMemoryText(in seam.PalaceMemory) error {
	if !utf8.ValidString(in.MemoryType) || len([]byte(in.MemoryType)) > maxMemoryType ||
		!utf8.ValidString(in.Subject) || len([]byte(in.Subject)) > maxMemoryText ||
		!utf8.ValidString(in.Content) || in.Content == "" || len([]byte(in.Content)) > seam.PalaceMemoryMaxContentBytes {
		return errors.New("memory text is invalid or exceeds its bound")
	}
	for _, values := range [2][]string{in.Keywords, in.Tags} {
		if len(values) > maxMemoryList {
			return errors.New("memory metadata list exceeds its bound")
		}
		for _, value := range values {
			if !utf8.ValidString(value) || len([]byte(value)) > maxMemoryListItem {
				return errors.New("memory metadata entry is invalid or exceeds its bound")
			}
		}
	}
	return nil
}

func validateMemoryRequest(in seam.PalaceMemoryMutation) error {
	if in.CommandID == "" || len([]byte(in.CommandID)) > maxMemoryCommandID || !utf8.ValidString(in.CommandID) ||
		in.Database == "" || !validName(in.Database) || !utf8.ValidString(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase {
		return errors.New("command or database is invalid")
	}
	if in.Action != "save" && in.Action != "delete" {
		return errors.New("memory action is unsupported")
	}
	if len([]byte(in.ExpectedUpdatedAt)) > maxInstructionRevision || !utf8.ValidString(in.ExpectedUpdatedAt) {
		return errors.New("expected memory version is invalid")
	}
	if in.Action == "save" {
		if in.Memory.ID < 0 || (in.Memory.ID == 0 && in.ExpectedUpdatedAt != "") || (in.Memory.ID > 0 && in.ExpectedUpdatedAt == "") {
			return errors.New("save version and memory identity do not match")
		}
		return validateMemoryText(in.Memory)
	}
	if in.Memory.ID < 1 || in.ExpectedUpdatedAt == "" {
		return errors.New("delete requires a memory identity and version")
	}
	return nil
}

// readExistingEngineLocked never creates a missing catalogued snapshot.
func (s *Store) readExistingEngineLocked(database string) (*snapshotData, error) {
	if s == nil || s.catalog == nil {
		return nil, errors.New("Palace catalog is unavailable")
	}
	if s.journalUncertain[database] {
		return nil, errors.New("Palace journal outcome is uncertain; reopen before reconciliation")
	}
	if _, ok := s.catalog[database]; !ok {
		return nil, errors.New("named Palace database is unavailable")
	}
	path := filepath.Join(s.dir, database+".gob")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		delete(s.engines, database)
		if err == nil {
			err = os.ErrInvalid
		}
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		delete(s.engines, database)
		return nil, err
	}
	snap, err := decodeSnapshotBytes(raw)
	if err != nil {
		delete(s.engines, database)
		return nil, err
	}
	if snap.Name != "" && snap.Name != database {
		delete(s.engines, database)
		return nil, errors.New("Palace snapshot identity does not match its catalog name")
	}
	snap, err = replayJournalFromStoreLocked(s, database, snap, raw)
	if err != nil {
		delete(s.engines, database)
		return nil, err
	}
	ensureSnapshotMaps(snap)
	s.engines[database] = snap
	return snap, nil
}

func memoryContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}
