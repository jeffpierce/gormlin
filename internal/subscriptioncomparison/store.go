package subscriptioncomparison

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

type CapturedValuator interface {
	ValueCapturedAttempts(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error)
}

// Store keeps the operator's charge evidence as lines of the usage log and
// serves it from memory. A charge is never rewritten: a correction is a new
// line that names the evidence it supersedes.
type Store struct {
	log      *usagelog.Log
	slog     *slog.Logger
	usage    seam.UsageScopeSnapshotReader
	valuer   CapturedValuator
	mu       sync.Mutex
	evidence []seam.SubscriptionChargeEvidence // append order
}

func NewStore(l *ledger.Ledger, usage seam.UsageScopeSnapshotReader, valuator CapturedValuator) *Store {
	logger := slog.Default()
	log := l.Homes().Usage
	s := &Store{log: log, slog: logger, usage: usage, valuer: valuator}
	log.Replay(func(line usagelog.Line) {
		if line.Kind == usagelog.KindCharge && line.Charge != nil {
			s.evidence = append(s.evidence, *line.Charge)
		}
	})
	logger.Info("subscription comparison: charge evidence loaded", "module", "subscriptioncomparison", "charges", len(s.evidence))
	return s
}

var _ seam.SubscriptionPeriodComparisonAuthority = (*Store)(nil)

var ErrInvalidRevision = errors.New("subscription comparison: superseded evidence is missing, out of scope, or already revised")

func (s *Store) ready() error {
	if s == nil || s.log == nil || s.usage == nil || s.valuer == nil {
		return errors.New("subscription comparison: authority dependencies are unavailable")
	}
	return nil
}
