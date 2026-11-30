package subscriptioncomparison

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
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
	now      func() time.Time // the clock a charge is stamped with; tests inject one
	mu       sync.Mutex
	evidence []seam.SubscriptionChargeEvidence // append order
	loaded   bool                              // evidence holds the usage log's charges (loadLocked)
}

func NewStore(l *homes.Homes, usage seam.UsageScopeSnapshotReader, valuator CapturedValuator) *Store {
	logger := slog.Default()
	log := l.Usage
	return &Store{log: log, slog: logger, usage: usage, valuer: valuator, now: time.Now}
}

var _ seam.SubscriptionPeriodComparisonAuthority = (*Store)(nil)

var ErrInvalidRevision = errors.New("subscription comparison: superseded evidence is missing, out of scope, or already revised")

func (s *Store) ready() error {
	if s == nil || s.log == nil || s.usage == nil || s.valuer == nil {
		return errors.New("subscription comparison: authority dependencies are unavailable")
	}
	return nil
}
