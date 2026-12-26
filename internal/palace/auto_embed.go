package palace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A save admits one durable revision. Superseding saves replace the job; a
// stale worker can never mark its replacement indexed.
type autoEmbedJob struct {
	UpdatedAt string
	CommandID string
	State     string
	Cause     string
}

func autoEmbedCommandID(database string, id int64, updated string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", database, id, updated)))
	return "palace-auto-" + hex.EncodeToString(sum[:])
}

// autoEmbedReceiptState is the automatic-embedding admission a mutation
// receipt reports: the job a save, an edit or a copy_forward queued for this
// revision (memoryMutation queues one for each); a delete has none.
func autoEmbedReceiptState(engine *snapshotData, receipt memoryMutationReceipt) (string, string) {
	switch receipt.Action {
	case "save", "edit", "copy_forward":
	default:
		return "not_applicable", ""
	}
	job, ok := engine.AutoEmbeds[receipt.Memory.ID]
	if ok && job.UpdatedAt == receipt.Memory.UpdatedAt.UTC().Format(time.RFC3339Nano) {
		return job.State, job.Cause
	}
	if ok {
		return "superseded", "newer_memory_revision"
	}
	return "not_queued", "historical_receipt_without_auto_embedding"
}

func hasQueuedAutoEmbeds(engine *snapshotData) bool {
	for _, job := range engine.AutoEmbeds {
		if job.State == "queued" {
			return true
		}
	}
	return false
}

// attachAuto makes a Palace save wake this service's automatic embedding.
func (s *IndexService) attachAuto() {
	if s.store == nil {
		return
	}
	s.store.mu.Lock()
	s.store.autoIndex = s
	s.store.mu.Unlock()
}

// registerAuto attaches and then wakes every database that already has queued
// automatic embeds. The store lock is taken one database at a time, so a Palace
// read waits for one file, not for the whole scan.
func (s *IndexService) registerAuto() {
	if s.store == nil {
		return
	}
	s.attachAuto()
	pending := make([]string, 0)
	for _, database := range s.catalogNames() {
		s.store.mu.Lock()
		engine, err := s.store.readExistingEngineLocked(database)
		queued := err == nil && hasQueuedAutoEmbeds(engine)
		retry := err == nil && hasRetryableAutoEmbeds(engine)
		s.store.mu.Unlock()
		if queued {
			pending = append(pending, database)
		}
		if retry {
			s.scheduleAutoRetry(database, "failed_before_open", false) // INFO re-arm, nothing failed here yet
		}
	}
	for _, database := range pending {
		s.wakeAuto(database)
	}
}

func (s *IndexService) detachAuto() {
	s.stopAutoRetries()
	if s.store == nil {
		return
	}
	s.store.mu.Lock()
	if s.store.autoIndex == s {
		s.store.autoIndex = nil
	}
	s.store.mu.Unlock()
}

func (s *IndexService) wakeAuto(database string) {
	s.mu.Lock()
	if s.closed || s.autoActive[database] {
		s.mu.Unlock()
		return
	}
	s.autoActive[database] = true
	s.wg.Add(1)
	s.mu.Unlock()
	go s.runAuto(database)
}

func (s *IndexService) runAuto(database string) {
	defer s.wg.Done()
	restart := true
	defer func() {
		s.mu.Lock()
		delete(s.autoActive, database)
		s.mu.Unlock()
		// A save can land between the final empty read and owner release.
		s.store.mu.Lock()
		engine, err := s.store.readExistingEngineLocked(database)
		pending := err == nil && hasQueuedAutoEmbeds(engine)
		s.store.mu.Unlock()
		if pending && restart {
			s.wakeAuto(database)
		}
	}()
	for s.ctx.Err() == nil {
		id, job, ok, err := s.nextAuto(database)
		if err != nil || !ok {
			if err != nil {
				restart = false
				s.indexDiagnostic("error", "", database, "auto_queue_read_failed", "snapshot_unavailable")
			}
			return
		}
		s.mu.Lock()
		_, explicitActive := s.active[database]
		s.mu.Unlock()
		if explicitActive {
			restart = false // the explicit worker wakes this queue on release
			return
		}
		ctx := workerContext(s.ctx, WriterKindAutoEmbedWorker, job.CommandID)
		_, embedErr := s.store.embedMemory(ctx, seam.PalaceEmbedRequest{CommandID: job.CommandID, Database: database, MemoryID: id}, job.UpdatedAt)
		if s.ctx.Err() != nil {
			return
		}
		state, cause := "indexed", ""
		if embedErr != nil {
			state, cause = "failed", "embedding_failed"
			if indexStale(embedErr) || indexMemoryMissing(embedErr) {
				state, cause = "superseded", "memory_revision_changed"
				if indexMemoryMissing(embedErr) {
					cause = "memory_deleted"
				}
			} else {
				var typed seam.TypedError
				if errors.As(embedErr, &typed) {
					cause = string(typed.Code)
					if kind := typed.UnderlyingCause.Type; kind == embeddingInputTooLongCause || kind == ollamalocal.Cause {
						cause = kind
					}
				}
			}
		}
		commit, err := s.settleAuto(database, id, job, state, cause)
		if err != nil {
			restart = false
			// The real persist error rides on the line (walframes_review FOUND a).
			s.store.semanticDiagnostic("error", "palace index maintenance", "module", "palace", "receipt", true, "action", "index",
				"run_id", job.CommandID, "database", database, "outcome", "auto_queue_settle_failed", "cause", "snapshot_save_failed", "error", err.Error())
			return
		}
		s.store.semanticDiagnostic("info", "palace automatic embedding", "action", "auto_embed", "command_id", job.CommandID,
			"database", database, "memory_id", id, "updated_at", job.UpdatedAt, "outcome", state, "cause", cause,
			"persisted", commit.persisted, "wal_sequence", commit.sequence)
		if autoEmbedRetryable(autoEmbedJob{State: state, Cause: cause}) {
			s.scheduleAutoRetry(database, cause, true)
		} else if state == "indexed" {
			s.resetAutoRetry(database)
		}
	}
}

func (s *IndexService) nextAuto(database string) (int64, autoEmbedJob, bool, error) {
	hold := s.store.lockFor("auto_embed_next", database)
	defer hold.unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return 0, autoEmbedJob{}, false, err
	}
	ids := make([]int64, 0, len(engine.AutoEmbeds))
	for id, job := range engine.AutoEmbeds {
		if job.State == "queued" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return 0, autoEmbedJob{}, false, nil
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	id := ids[0]
	return id, engine.AutoEmbeds[id], true, nil
}

// settleAuto records a job's outcome. A job the embed already settled (its
// commit marks it indexed) or a superseded one is left as it is: persisted
// is "unchanged" then.
func (s *IndexService) settleAuto(database string, id int64, observed autoEmbedJob, state, cause string) (stateCommit, error) {
	hold := s.store.lockFor("auto_embed_settle", database)
	defer hold.unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return stateCommit{}, err
	}
	current, ok := engine.AutoEmbeds[id]
	if !ok || current.UpdatedAt != observed.UpdatedAt || current.CommandID != observed.CommandID || current.State != "queued" {
		return stateCommit{persisted: "unchanged", sequence: engine.AppliedWALSequence}, nil
	}
	c := s.store.shareLocked("auto_embed_settle", database, engine)
	current.State, current.Cause = state, cause
	c.autoEmbeds()[id] = current
	s.store.engines[database] = c.next
	commit, err := s.store.saveStateLocked(database, frameKindAutoEmbed, engine, stateTouch{command: observed.CommandID, autoEmbeds: []int64{id}})
	if err != nil {
		delete(s.store.engines, database)
		return stateCommit{}, err
	}
	return commit, nil
}
