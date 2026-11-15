// Package answersave composes retained conversation text with the private
// Palace store. The browser library remembers only the outcome of each save.
package answersave

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Coordinator struct {
	db      *homes.Homes
	library *library.Store
	palace  seam.PalaceAnswerStore
	log     *slog.Logger
}

// New takes the host's one browser library: the answer references and save
// outcomes it holds are the browser session's in-process memory.
func New(db *homes.Homes, answers *library.Store, palace seam.PalaceAnswerStore, log *slog.Logger) *Coordinator {
	if log == nil {
		log = slog.Default()
	}
	return &Coordinator{db: db, library: answers, palace: palace, log: log}
}

// Run reports the save state of one retained answer; with save set it imports
// the answer into the default Palace database first. An answer already saved
// is reported, not saved again.
func (c *Coordinator) Run(ctx context.Context, endpoint seam.SurfaceEndpoint, answerID string, save bool) seam.BrowserAnswerPalaceSave {
	state := seam.BrowserAnswerPalaceSave{AnswerID: answerID, State: "unavailable"}
	if c == nil || c.db == nil || c.palace == nil {
		return failed(state, "palace_unavailable", "Palace storage is unavailable.")
	}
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
	state.Source = payload.Source
	previous, err := c.library.LoadAnswerPalace(ctx, payload.Source.PrincipalID, answerID)
	if err != nil {
		return c.failure(state, "palace_state_read_failed", err)
	}
	if previous != nil && previous.State == "saved" {
		return *previous
	}
	if !save {
		state.State = "unsaved"
		return state
	}
	_, state.Database, err = c.palace.Databases(ctx)
	if err != nil {
		return c.failure(state, "palace_destination_unavailable", err)
	}
	if state.Database == "" {
		return failed(state, "palace_destination_unavailable", "No default Palace database is configured.")
	}
	proof, err := c.palace.ImportAnswer(ctx, state.Database, payload)
	if err != nil {
		state = c.failure(state, "palace_import_failed", err)
		return state
	}
	state.State, state.MemoryID = "saved", proof.MemoryID
	if err := c.library.RememberAnswerPalace(state); err != nil {
		c.log.Warn("browser answer Palace outcome not remembered", "module", "browser", "answer_id", answerID, "error", err.Error())
	}
	c.log.Info("browser answer Palace save committed", "module", "browser", "answer_id", answerID,
		"operation_id", state.Source.OperationID, "database", state.Database, "memory_id", proof.MemoryID)
	return state
}

func failed(state seam.BrowserAnswerPalaceSave, code, message string) seam.BrowserAnswerPalaceSave {
	state.State, state.ErrorCode, state.Error = "failed", code, message
	return state
}

func (c *Coordinator) failure(state seam.BrowserAnswerPalaceSave, code string, err error) seam.BrowserAnswerPalaceSave {
	effect := "answer_not_saved_to_palace"
	// Import includes durable commit and readback. Its error alone cannot prove
	// that no memory landed; retry reconciles the same source identity in Palace.
	if code == "palace_import_failed" {
		effect = "answer_save_outcome_unconfirmed"
	}
	c.log.Warn("browser answer Palace operation failed", "effect", effect, "module", "browser", "answer_id", state.AnswerID,
		"operation_id", state.Source.OperationID, "error_code", code, "error", err.Error())
	return failed(state, code, fmt.Sprintf("%s: %s", code, err.Error()))
}
