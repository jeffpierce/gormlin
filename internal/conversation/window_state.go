package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const primaryWindowSlot = "primary"

func (s *Store) BindPrimaryConversationWindow(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.WindowConversationState{}, err
	}
	var windowID string
	err = tx.QueryRow(ctx, `SELECT window_id FROM conversation_window_state WHERE principal_id=? AND window_slot=?`,
		string(endpoint.PrincipalID), primaryWindowSlot).Scan(&windowID)
	if errors.Is(err, sql.ErrNoRows) {
		windowID = string(seam.NewOpaqueID())
		selection, readErr := readSelectionTx(ctx, tx, endpoint.PrincipalID)
		if readErr != nil {
			return seam.WindowConversationState{}, readErr
		}
		initialized := 0
		if selection.ConversationID != nil {
			initialized = 1
		}
		var active any
		if selection.ConversationID != nil {
			active = string(*selection.ConversationID)
		}
		_, err = tx.Exec(ctx, `INSERT INTO conversation_window_state(window_id,principal_id,window_slot,revision,initialized,active_conversation_id,updated_at)
			VALUES(?,?,?,?,?,?,?)`, windowID, string(endpoint.PrincipalID), primaryWindowSlot, 0, initialized,
			active, timeValue(selection.UpdatedAt))
		if err != nil {
			return seam.WindowConversationState{}, err
		}
		if selection.ConversationID != nil {
			_, err = tx.Exec(ctx, `INSERT INTO conversation_window_tabs(window_id,position,conversation_id) VALUES(?,?,?)`, windowID, 0, string(*selection.ConversationID))
			if err != nil {
				return seam.WindowConversationState{}, err
			}
		}
	} else if err != nil {
		return seam.WindowConversationState{}, err
	}
	if err = bindWindowEndpoint(ctx, tx, endpoint, seam.OpaqueID(windowID)); err != nil {
		return seam.WindowConversationState{}, err
	}
	state, err := readWindowStateTx(ctx, tx, endpoint)
	if err != nil {
		return state, err
	}
	if err = tx.Commit(); err != nil {
		return seam.WindowConversationState{}, err
	}
	return state, nil
}

func (s *Store) ReadWindowConversationState(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	defer tx.Close()
	return readWindowStateTx(ctx, tx, endpoint)
}

type windowStateReader interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func readWindowStateTx(ctx context.Context, q windowStateReader, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	if err := requireEndpointTx(ctx, q, endpoint); err != nil {
		return seam.WindowConversationState{}, err
	}
	var state seam.WindowConversationState
	var active, updated sql.NullString
	err := q.QueryRow(ctx, `SELECT s.window_id,s.revision,s.initialized,s.active_conversation_id,s.updated_at
		FROM conversation_window_endpoints e JOIN conversation_window_state s ON s.window_id=e.window_id AND s.principal_id=e.principal_id
		WHERE e.endpoint_id=? AND e.endpoint_generation=? AND e.principal_id=?`,
		string(endpoint.EndpointID), endpoint.Generation, string(endpoint.PrincipalID)).Scan(
		&state.WindowID, &state.Revision, &state.Initialized, &active, &updated)
	if err != nil {
		return state, err
	}
	if active.Valid {
		id := seam.OpaqueID(active.String)
		state.ActiveConversationID = &id
	}
	if updated.Valid {
		at, parseErr := time.Parse(time.RFC3339Nano, updated.String)
		if parseErr != nil {
			return state, parseErr
		}
		state.UpdatedAt = &at
	}
	state.Tabs = make([]seam.WindowConversationTab, 0)
	rows, err := q.Query(ctx, `SELECT conversation_id FROM conversation_window_tabs WHERE window_id=? ORDER BY position`, string(state.WindowID))
	if err != nil {
		return state, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return state, err
		}
		state.Tabs = append(state.Tabs, seam.WindowConversationTab{ConversationID: seam.OpaqueID(id)})
	}
	return state, rows.Err()
}

func bindWindowEndpoint(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, windowID seam.OpaqueID) error {
	var existing string
	err := tx.QueryRow(ctx, `SELECT window_id FROM conversation_window_endpoints WHERE endpoint_id=? AND endpoint_generation=?`,
		string(endpoint.EndpointID), endpoint.Generation).Scan(&existing)
	if err == nil {
		if existing != string(windowID) {
			return errors.New("endpoint is already bound to another logical window")
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_window_endpoints(endpoint_id,endpoint_generation,window_id,principal_id) VALUES(?,?,?,?)`,
		string(endpoint.EndpointID), endpoint.Generation, string(windowID), string(endpoint.PrincipalID))
	return err
}

func updateSelectionProjection(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, active *seam.OpaqueID, now time.Time) error {
	current, err := readSelectionTx(ctx, tx, principal)
	if err != nil {
		return err
	}
	var activeID any
	if active != nil {
		activeID = string(*active)
	}
	_, err = tx.Exec(ctx, `INSERT INTO principal_conversation_selection(principal_id,conversation_id,revision,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(principal_id) DO UPDATE SET conversation_id=excluded.conversation_id,revision=excluded.revision,updated_at=excluded.updated_at`,
		string(principal), activeID, current.Revision+1, now.Format(time.RFC3339Nano))
	return err
}

func timeValue(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}

var _ seam.ConversationWindowStateStore = (*Store)(nil)
