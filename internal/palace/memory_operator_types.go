package palace

import (
	"context"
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
	if snap.EmbeddingReceipts == nil {
		snap.EmbeddingReceipts = map[string]semanticEmbeddingReceipt{}
	}
	if snap.AutoEmbeds == nil {
		snap.AutoEmbeds = map[int64]autoEmbedJob{}
	}
	if snap.IndexRuns == nil {
		snap.IndexRuns = map[string]indexRun{}
	}
	if snap.GraphReceipts == nil {
		snap.GraphReceipts = map[string]graphMutationReceipt{}
	}
}

func memoryError(code seam.Code, phase seam.Phase, retry seam.Retryability, message, cause string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

// memoryDiagnostic: replaced is the stored version the write overwrote ("" for a create).
func (s *Store) memoryDiagnostic(level, commandID, database, action string, id int64, replaced, result, outcome, cause string, extra ...any) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "receipt", true, "command_id", commandID, "database", database, "action", action, "memory_id", id,
		"replaced_updated_at", replaced, "result_version", result, "outcome", outcome, "cause", cause}
	args = append(args, extra...)
	if level == "error" {
		logOutcome(s.log, outcome, "palace memory mutation", args...)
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
	if in.Action != "save" && in.Action != "delete" && in.Action != "edit" && in.Action != "copy_forward" {
		return errors.New("memory action is unsupported")
	}
	if in.Action == "edit" {
		if in.Memory.ID < 1 || len(in.Edits) == 0 {
			return errors.New("edit requires a memory identity and edits")
		}
		for _, edit := range in.Edits {
			if edit.Search == "" || !utf8.ValidString(edit.Search) || (edit.Replace != nil && !utf8.ValidString(*edit.Replace)) {
				return errors.New("edit search or replacement is invalid")
			}
		}
		return nil
	}
	if in.Action == "copy_forward" {
		if in.Memory.ID < 1 {
			return errors.New("copy_forward requires a memory identity")
		}
		return nil
	}
	if in.Action == "save" {
		if in.Memory.ID < 0 {
			return errors.New("save memory identity is negative")
		}
		if in.Memory.ID == 0 && (in.KeepKeywords || in.KeepTags || in.KeepFoundational) {
			return errors.New("keep_keywords, keep_tags and keep_foundational apply only to an update")
		}
		if in.KeepContent {
			if in.Memory.ID == 0 || in.Memory.Content != "" {
				return errors.New("keep_content applies only to an update that sends no content")
			}
			// The kept body was validated when it was stored; check the rest on a placeholder.
			probe := in.Memory
			probe.Content = "-"
			return validateMemoryText(probe)
		}
		return validateMemoryText(in.Memory)
	}
	if in.Memory.ID < 1 {
		return errors.New("delete requires a memory identity")
	}
	return nil
}

// readExistingEngineLocked never creates a missing catalogued snapshot.
func (s *Store) readExistingEngineLocked(database string) (*snapshotData, error) {
	if s == nil || s.catalog == nil {
		return nil, errCatalogUnavailable
	}
	if _, ok := s.catalog[database]; !ok {
		return nil, errDatabaseNotCatalogued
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
