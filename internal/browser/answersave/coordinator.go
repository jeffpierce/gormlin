// Package answersave composes retained conversation text with the private
// Palace store. Only identity, digest and receipt metadata stay in the
// browser library's in-process memory.
package answersave

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Coordinator struct {
	mu      sync.Mutex
	db      *homes.Homes
	library *library.Store
	palace  seam.PalaceAnswerStore
	log     *slog.Logger
}

// New takes the host's one browser library: the answer references and Palace
// intents it reads are the browser session's in-process memory.
func New(db *homes.Homes, answers *library.Store, palace seam.PalaceAnswerStore, log *slog.Logger) *Coordinator {
	if log == nil {
		log = slog.Default()
	}
	return &Coordinator{db: db, library: answers, palace: palace, log: log}
}

// Run resolves the durable answer before selecting a destination or writing.
// A busy response is retryable and never waits behind unbounded Palace I/O.
func (c *Coordinator) Run(ctx context.Context, endpoint seam.SurfaceEndpoint, answerID string, save bool) seam.BrowserAnswerPalaceSave {
	state := seam.BrowserAnswerPalaceSave{AnswerID: answerID, State: "unavailable"}
	if c == nil || c.db == nil || c.palace == nil {
		return failed(state, "palace_unavailable", "Palace storage is unavailable.")
	}
	if !c.mu.TryLock() {
		return failed(state, "palace_busy", "Another Palace save is being checked. Retry shortly.")
	}
	defer c.mu.Unlock()
	ref, err := c.library.LoadAnswerReference(ctx, answerID)
	if err != nil {
		return c.failure(state, "answer_reference_read_failed", err)
	}
	if ref == nil {
		return failed(state, "answer_reference_unavailable", "Save the answer reference before saving to Palace. Closed answers cannot be saved.")
	}
	payload, err := conversation.ReadRetainedAnswer(ctx, c.db, endpoint, *ref)
	if err != nil {
		return c.failure(state, "retained_answer_unavailable", err)
	}
	state.Source, state.SourceKey, state.PayloadDigest = payload.Source, payload.SourceKey, payload.PayloadDigest
	previous, err := c.library.LoadAnswerPalace(ctx, payload.Source.PrincipalID, answerID)
	if err != nil {
		return c.failure(state, "palace_intent_read_failed", err)
	}
	if previous != nil {
		if previous.Source != payload.Source || previous.SourceKey != payload.SourceKey || previous.PayloadDigest != payload.PayloadDigest {
			return failed(state, "palace_source_conflict", "The retained answer no longer matches its original save identity.")
		}
		state = *previous
		if state.State == "saved" {
			return c.verify(ctx, state)
		}
	}
	if !save {
		if previous == nil {
			state.State = "unsaved"
		}
		return state
	}
	if previous == nil {
		_, state.Database, err = c.palace.Databases(ctx)
		if err != nil {
			return c.failure(state, "palace_destination_unavailable", err)
		}
		if state.Database == "" {
			return failed(state, "palace_destination_unavailable", "No default Palace database is configured.")
		}
	}
	state.State, state.ErrorCode, state.Error = "pending", "", ""
	prepared, err := c.library.PrepareAnswerPalace(ctx, state)
	if err != nil {
		return c.failure(state, "palace_intent_write_failed", err)
	}
	state = prepared
	c.log.Info("browser answer Palace save pending", "module", "browser", "answer_id", answerID,
		"operation_id", payload.Source.OperationID, "source_key", payload.SourceKey, "database", state.Database)
	proof, err := c.palace.ImportAnswer(ctx, state.Database, payload)
	if err != nil {
		state = c.failure(state, "palace_import_failed", err)
		if _, settleErr := c.library.SettleAnswerPalace(ctx, state); settleErr != nil {
			c.log.Warn("browser answer Palace failure receipt not persisted", "module", "browser", "source_key", state.SourceKey, "error", settleErr.Error())
			state.Error += " The failure receipt could not be recorded; retry will reconcile the original save."
		}
		return state
	}
	state.State, state.Receipt, state.ErrorCode, state.Error = "saved", &proof, "", ""
	settled, err := c.library.SettleAnswerPalace(ctx, state)
	if err != nil {
		state = c.failure(state, "palace_receipt_unconfirmed", err)
		state.State = "pending"
		state.Error = "Palace returned a save receipt, but the app could not record it. Retry to reconcile this same save."
		return state
	}
	c.log.Info("browser answer Palace save committed", "module", "browser", "receipt", true,
		"answer_id", answerID, "operation_id", state.Source.OperationID, "source_key", state.SourceKey,
		"database", state.Database, "memory_id", proof.MemoryID, "receipt_id", proof.ReceiptID)
	return settled
}

func (c *Coordinator) verify(ctx context.Context, state seam.BrowserAnswerPalaceSave) seam.BrowserAnswerPalaceSave {
	if state.Receipt == nil {
		return failed(state, "palace_receipt_missing", "The saved state has no Palace receipt to verify.")
	}
	proof, err := c.palace.VerifyAnswer(ctx, *state.Receipt)
	if err != nil {
		return c.failure(state, "palace_verification_failed", err)
	}
	state.Receipt = &proof
	state.ErrorCode, state.Error = "", ""
	return state
}

func failed(state seam.BrowserAnswerPalaceSave, code, message string) seam.BrowserAnswerPalaceSave {
	state.State, state.ErrorCode, state.Error = "failed", code, message
	state.Receipt = nil
	return state
}

func (c *Coordinator) failure(state seam.BrowserAnswerPalaceSave, code string, err error) seam.BrowserAnswerPalaceSave {
	c.log.Warn("browser answer Palace operation failed", "module", "browser", "answer_id", state.AnswerID,
		"operation_id", state.Source.OperationID, "source_key", state.SourceKey, "error_code", code, "error", err.Error())
	return failed(state, code, fmt.Sprintf("%s: %s", code, boundedCause(err.Error())))
}

func boundedCause(cause string) string {
	const limit = 500
	if len(cause) > limit {
		return cause[:limit] + "…"
	}
	return cause
}
