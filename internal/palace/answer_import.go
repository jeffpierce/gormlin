package palace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const browserAnswerSubject = "Browser answer"

func (s *Store) ImportAnswer(ctx context.Context, database string, in seam.PalaceAnswerImport) (seam.PalaceAnswerReceipt, error) {
	if err := validateAnswerImport(ctx, in); err != nil {
		return seam.PalaceAnswerReceipt{}, err
	}
	s.mu.Lock()
	defer func() {
		owner := s.autoIndex
		s.mu.Unlock()
		if owner != nil {
			owner.wakeAuto(database)
		}
	}()
	database = s.resolveAnswerDatabase(database)
	if err := contextErr(ctx); err != nil {
		return seam.PalaceAnswerReceipt{}, err
	}
	if _, ok := s.catalog[database]; !ok {
		return seam.PalaceAnswerReceipt{}, fmt.Errorf("palace: answer database %q not found", database)
	}
	disk, err := s.readAnswerSnapshot(database)
	if err != nil {
		s.invalidateAnswerCache(database)
		return seam.PalaceAnswerReceipt{}, s.answerStorageFailure("read", database, in.SourceKey, err)
	}
	if disk.Name != "" && disk.Name != database {
		s.invalidateAnswerCache(database)
		return seam.PalaceAnswerReceipt{}, s.answerFailure("database_identity_changed", database, in.SourceKey, errors.New("palace: answer snapshot database identity changed"))
	}
	if cached := s.engines[database]; cached != nil {
		if _, known := cached.BrowserImports[in.SourceKey]; known {
			if _, present := disk.BrowserImports[in.SourceKey]; !present {
				s.invalidateAnswerCache(database)
				return seam.PalaceAnswerReceipt{}, s.answerFailure("cached_import_missing_on_disk", database, in.SourceKey, errors.New("palace: cached answer import is absent from disk"))
			}
		}
	}
	if saved, ok := disk.BrowserImports[in.SourceKey]; ok {
		if !sameAnswerSource(saved, in) || saved.PayloadDigest != in.PayloadDigest {
			return seam.PalaceAnswerReceipt{}, s.answerFailure("source_or_payload_conflict", database, in.SourceKey, errors.New("palace: answer source identity or payload conflicts"))
		}
		receipt, err := verifyAnswerSnapshot(disk, database, receiptForImport(saved, database, time.Time{}))
		if err != nil {
			s.invalidateAnswerCache(database)
			return seam.PalaceAnswerReceipt{}, s.answerFailure("replay_verification_failed", database, in.SourceKey, err)
		}
		receipt.VerifiedAt = time.Now().UTC().Format(time.RFC3339Nano)
		// disk is a private read used only to verify; the published engine stays
		// the Store's own (engine_published.go), so nothing is re-cached here.
		return receipt, nil
	}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceAnswerReceipt{}, err
	}
	now := time.Now().UTC()
	candidate := cloneSnapshot(disk)
	if candidate.NextID < 1 {
		candidate.NextID = 1
	}
	id := candidate.NextID
	for existingID := range candidate.Memories {
		if existingID == int64(^uint64(0)>>1) {
			return seam.PalaceAnswerReceipt{}, s.answerFailure("memory_id_exhausted", database, in.SourceKey, errors.New("palace: no memory ID is available"))
		}
		if existingID >= id {
			id = existingID + 1
		}
	}
	if id == int64(^uint64(0)>>1) {
		return seam.PalaceAnswerReceipt{}, s.answerFailure("memory_id_exhausted", database, in.SourceKey, errors.New("palace: no memory ID is available"))
	}
	candidate.NextID = id + 1
	memory := browserImportMemory(in, id, now)
	// The import is its own route: the host stamps it WriterKindBrowserImport.
	// A context with no stamp is recorded host-api and logged, never the prime.
	writer := s.writerStamp(ctx, "ImportAnswer")
	memory.CreatedBy, memory.UpdatedBy = stampPtr(writer), stampPtr(writer)
	s.writerDecision("answer_import", database, in.SourceKey, writer)
	candidate.Memories[id] = &memory
	queueAutoEmbed(candidate, database, memory)
	item := browserAnswerImport{PrincipalID: in.Source.PrincipalID, ConversationID: in.Source.ConversationID,
		OperationID: in.Source.OperationID, MessageID: in.Source.MessageID, SourceKey: in.SourceKey,
		PayloadDigest: in.PayloadDigest, ObservedURL: in.ObservedURL, MemoryID: id,
		ReceiptID: "browser-answer:" + in.SourceKey, SavedAt: now.Format(time.RFC3339Nano), VerifiedAt: now.Format(time.RFC3339Nano)}
	candidate.BrowserImports[in.SourceKey] = item
	receipt := receiptForImport(item, database, now)
	cite, err := s.stageCitationSnapshotLocked(database, disk, candidate, []int64{id}, now, writer)
	if err != nil {
		return seam.PalaceAnswerReceipt{}, s.answerFailure("citation_stage_failed", database, in.SourceKey, err)
	}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceAnswerReceipt{}, err
	}
	if err := s.writeAnswerSnapshot(database, candidate); err != nil {
		// Rename errors are not safely classifiable here. Reloading later from
		// disk is safer than retaining a cache that may disagree with it.
		delete(s.engines, database)
		return seam.PalaceAnswerReceipt{}, s.answerStorageFailure("write", database, in.SourceKey, err)
	}
	// The memory is on disk from here, so its cross-database rows settle now,
	// before the readback check below can return.
	s.settleCitationSnapshotLocked("answer_import", cite, writer, now)
	disk, err = s.readAnswerSnapshot(database)
	if err != nil {
		delete(s.engines, database)
		return seam.PalaceAnswerReceipt{}, s.answerStorageFailure("readback", database, in.SourceKey, err)
	}
	verified, err := verifyAnswerSnapshot(disk, database, receipt)
	if err != nil {
		delete(s.engines, database)
		return seam.PalaceAnswerReceipt{}, s.answerFailure("readback_verification_failed", database, in.SourceKey, err)
	}
	verified.VerifiedAt = time.Now().UTC().Format(time.RFC3339Nano)
	// The readback verified the committed candidate, which is the published
	// engine now; VerifiedAt is the receipt's, never a durable field.
	return verified, nil
}

func (s *Store) resolveAnswerDatabase(database string) string {
	if database == "" {
		return s.defaultDB
	}
	return database
}

func validateAnswerImport(ctx context.Context, in seam.PalaceAnswerImport) error {
	if err := contextErr(ctx); err != nil {
		return err
	}
	ids := []string{in.Source.ConversationID, in.Source.OperationID, in.Source.MessageID}
	for _, value := range ids {
		if value == "" || len(value) > 512 || !utf8.ValidString(value) {
			return errors.New("palace: answer source identity is invalid")
		}
	}
	if in.Subject != browserAnswerSubject || !utf8.ValidString(in.Content) || len(in.Content) > seam.PalaceMemoryMaxContentBytes || !utf8.ValidString(in.ObservedURL) {
		return errors.New("palace: answer content is invalid")
	}
	if in.SourceKey != answerSourceKey(in.Source) || in.PayloadDigest != answerPayloadDigest(in) {
		return errors.New("palace: answer source or payload digest is invalid")
	}
	return nil
}

func contextErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

func answerSourceKey(source seam.RetainedAnswerSource) string {
	return digestJSON("browser-answer-v1", source.PrincipalID, source.ConversationID, source.OperationID)
}

func answerPayloadDigest(in seam.PalaceAnswerImport) string {
	return digestJSON(in.Source.MessageID, in.Subject, in.Content, in.ObservedURL)
}

func digestJSON(values ...string) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(values); err != nil {
		return ""
	}
	raw := bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func sameAnswerSource(saved browserAnswerImport, in seam.PalaceAnswerImport) bool {
	return saved.SourceKey == in.SourceKey && saved.ConversationID == in.Source.ConversationID && saved.OperationID == in.Source.OperationID && saved.MessageID == in.Source.MessageID && saved.ObservedURL == in.ObservedURL
}

func receiptForImport(item browserAnswerImport, database string, verified time.Time) seam.PalaceAnswerReceipt {
	verifiedAt := item.VerifiedAt
	if !verified.IsZero() {
		verifiedAt = verified.UTC().Format(time.RFC3339Nano)
	}
	return seam.PalaceAnswerReceipt{SourceKey: item.SourceKey, PayloadDigest: item.PayloadDigest,
		Database: database, MemoryID: item.MemoryID, ReceiptID: item.ReceiptID,
		SavedAt: item.SavedAt, VerifiedAt: verifiedAt}
}

func (s *Store) writeAnswerSnapshot(database string, candidate *snapshotData) error {
	return s.commitSnapshotCandidateLocked(database, candidate, "answer_import")
}

func gobEncodeSync(w io.Writer, value *snapshotData) error {
	if err := gob.NewEncoder(w).Encode(value); err != nil {
		return err
	}
	if file, ok := w.(*os.File); ok {
		return file.Sync()
	}
	return nil
}

func (s *Store) readAnswerSnapshot(database string) (*snapshotData, error) {
	f, err := os.Open(filepath.Join(s.dir, database+".gob"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	snap, err := decodeSnapshotBytes(raw)
	if err != nil {
		return nil, err
	}
	replayed, _, _, _, err := replayJournalFromStoreLocked(s, database, snap, digestBytes(raw))
	return replayed, err
}

func verifyAnswerSnapshot(snap *snapshotData, database string, receipt seam.PalaceAnswerReceipt) (seam.PalaceAnswerReceipt, error) {
	if snap.Name != "" && snap.Name != database {
		return seam.PalaceAnswerReceipt{}, errors.New("palace: answer snapshot database identity changed")
	}
	item, ok := snap.BrowserImports[receipt.SourceKey]
	if !ok {
		return seam.PalaceAnswerReceipt{}, errors.New("palace: imported answer provenance is missing")
	}
	if item.SourceKey != receipt.SourceKey || item.SourceKey != answerSourceKey(seam.RetainedAnswerSource{PrincipalID: item.PrincipalID, ConversationID: item.ConversationID, OperationID: item.OperationID}) || item.PayloadDigest != receipt.PayloadDigest || item.MemoryID != receipt.MemoryID || item.ReceiptID != receipt.ReceiptID || item.SavedAt == "" || item.SavedAt != receipt.SavedAt {
		return seam.PalaceAnswerReceipt{}, errors.New("palace: imported answer provenance changed")
	}
	memory := snap.Memories[item.MemoryID]
	if memory == nil || memory.ID != item.MemoryID || memory.Subject != browserAnswerSubject || memory.MemoryType != "browser_answer" {
		return seam.PalaceAnswerReceipt{}, errors.New("palace: imported answer memory is missing or edited")
	}
	if answerPayloadDigest(seam.PalaceAnswerImport{Source: seam.RetainedAnswerSource{MessageID: item.MessageID}, Subject: memory.Subject, Content: memory.Content, ObservedURL: item.ObservedURL}) != item.PayloadDigest {
		return seam.PalaceAnswerReceipt{}, errors.New("palace: imported answer content was edited")
	}
	if receipt.SourceKey != item.SourceKey || receipt.Database != database {
		return seam.PalaceAnswerReceipt{}, errors.New("palace: answer receipt does not match disk")
	}
	return receiptForImport(item, database, time.Time{}), nil
}
