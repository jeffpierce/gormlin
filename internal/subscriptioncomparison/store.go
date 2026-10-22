package subscriptioncomparison

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type CapturedValuator interface {
	ValueCapturedAttempts(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error)
}

type Store struct {
	ledger *ledger.Ledger
	usage  seam.UsageScopeSnapshotReader
	valuer CapturedValuator
}

func NewStore(l *ledger.Ledger, usage seam.UsageScopeSnapshotReader, valuator CapturedValuator) *Store {
	return &Store{ledger: l, usage: usage, valuer: valuator}
}

var _ seam.SubscriptionPeriodComparisonAuthority = (*Store)(nil)

var ErrIdempotencyConflict = errors.New("subscription comparison: command ID was already used with a different charge payload")
var ErrInvalidRevision = errors.New("subscription comparison: superseded evidence is missing, out of scope, or already revised")

func (s *Store) ready() error {
	if s == nil || s.ledger == nil || s.usage == nil || s.valuer == nil {
		return errors.New("subscription comparison: authority dependencies are unavailable")
	}
	return nil
}
