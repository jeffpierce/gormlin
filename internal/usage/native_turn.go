package usage

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// BindNativeTurn records the exact turn returned by native turn/start. The
// bind is monotonic: an empty stored turn may become one exact nonempty turn;
// no other identity transition is accepted.
func (s *Store) BindNativeTurn(ctx context.Context, id seam.OpaqueID, session seam.ProviderSession) error {
	if session.ProviderSessionID == "" || session.ProviderTurnID == "" {
		return errors.New("native usage turn identity incomplete")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := loadView(ctx, tx, id)
	if err != nil {
		return err
	}
	if v.Attribution.Historical {
		return errors.New("native usage turn cannot bind historical attempt")
	}
	if v.Attribution.NativeContextMode == "" {
		return errors.New("native usage turn requires native attempt")
	}
	if v.EffectAt == nil {
		return errors.New("native usage turn before effect reservation")
	}
	if v.NoEffectQualified {
		return errors.New("native usage turn cannot bind no-effect attempt")
	}
	if v.ProviderSession == nil || v.ProviderSession.ProviderSessionID == "" || v.ProviderSession.ProviderSessionID != session.ProviderSessionID {
		return errors.New("native usage thread mismatch")
	}
	stored := v.ProviderSession.ProviderTurnID
	if stored != "" {
		if stored == session.ProviderTurnID {
			return nil
		}
		return errors.New("native usage turn mismatch")
	}
	if v.FinishedAt != nil {
		return errors.New("native usage turn cannot bind finalized attempt")
	}
	bound := *v.ProviderSession
	bound.ProviderTurnID = session.ProviderTurnID
	v.ProviderSession = &bound
	if err = saveView(ctx, tx, v); err != nil {
		return err
	}
	if err = bump(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.log.Info("usage: native turn bound", "module", "usage", "receipt", true, "operation_id", v.Attribution.OperationID, "trace_id", v.Attribution.TraceID, "attempt_id", id, "provider_session_id", session.ProviderSessionID, "provider_turn_id", session.ProviderTurnID)
	return nil
}

var _ seam.NativeUsageTurnWriter = (*Store)(nil)
