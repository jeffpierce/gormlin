package palace

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const aboutDatabaseDescription = "Notes about the person this Gormlin works for"

// About database outcomes for a new profile's setup.
const (
	AboutDatabaseCreated       = "created"
	AboutDatabaseExistingEmpty = "existing_empty"
)

// EnsureAboutDatabase gives a new profile's setup the about database
// (seam.PalaceAboutDatabase). It creates it, or reports AboutDatabaseExistingEmpty
// for one already catalogued with no memory, which holds nothing to adopt. A
// catalogued about database that holds memories is refused: it is someone's
// data, and only the person routes it. CreateDatabase stays the sole catalog
// writer; a create that loses a race reuses the winner only when it is empty.
func (s *Store) EnsureAboutDatabase(ctx context.Context) (string, error) {
	if s == nil {
		return "", errors.New("palace: about database has no store")
	}
	name := seam.PalaceAboutDatabase
	s.mu.Lock()
	_, exists := s.catalog[name]
	s.mu.Unlock()
	if !exists {
		ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "ensure_about_database"})
		_, err := s.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "gormlin.setup.about.v1", Name: name, Description: aboutDatabaseDescription})
		var typed seam.TypedError
		if err == nil {
			return AboutDatabaseCreated, nil
		}
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "database_exists" {
			return "", err
		}
	}
	held, err := s.DatabaseHoldsMemories(ctx, name)
	if err != nil {
		return "", err
	}
	if held {
		return "", fmt.Errorf("palace: database %q already holds memories", name)
	}
	return AboutDatabaseExistingEmpty, nil
}

// DatabaseHoldsMemories reports whether a catalogued database holds at least one
// memory, archived or not.
func (s *Store) DatabaseHoldsMemories(ctx context.Context, database string) (bool, error) {
	view, err := s.AcquireView(ctx, database)
	if err != nil {
		return false, err
	}
	defer view.Release()
	held := false
	if err := view.EachMemory(ctx, func(Memory) bool { held = true; return false }); err != nil {
		return false, err
	}
	return held, nil
}
