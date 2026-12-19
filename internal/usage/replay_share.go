package usage

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// replayShare makes equal values in a replayed ledger one value in memory. The
// book keeps every request of the loaded months, and nearly all of a request's
// text (account, route, credential, lane, model, window settings) is one of a
// handful of values that each line decodes again. Sharing them is safe because
// a stored state is frozen (book.matchingShared): put and get deep-copy, and
// no writer changes a stored value in place. It lives for one replay.
type replayShare struct {
	text        map[string]string
	models      map[seam.RouteModelIntent]*seam.RouteModelCoordinate
	windows     map[modelWindowKey]*seam.UsageModelWindow
	compactions map[seam.ContextCompactionSettings]*seam.ContextCompactionSettings
	allowances  map[allowanceWindowKey]*seam.AllowanceWindow
	overages    map[seam.AllowanceOverage]*seam.AllowanceOverage
}

// The keys name a time by its instant and zone offset, which is what a saved
// time holds.
type modelWindowKey struct {
	observation seam.OpaqueID
	model       string
	limit       int64
	at          timeKey
}

type allowanceWindowKey struct {
	utilization float64
	status      string
	resets      timeKey
}

type timeKey struct {
	set       bool
	unix      int64
	nano      int
	offsetSec int
}

func keyOf(at *time.Time) timeKey {
	if at == nil {
		return timeKey{}
	}
	_, offset := at.Zone()
	return timeKey{set: true, unix: at.Unix(), nano: at.Nanosecond(), offsetSec: offset}
}

func newReplayShare() *replayShare {
	return &replayShare{text: map[string]string{}, models: map[seam.RouteModelIntent]*seam.RouteModelCoordinate{},
		windows:     map[modelWindowKey]*seam.UsageModelWindow{},
		compactions: map[seam.ContextCompactionSettings]*seam.ContextCompactionSettings{},
		allowances:  map[allowanceWindowKey]*seam.AllowanceWindow{},
		overages:    map[seam.AllowanceOverage]*seam.AllowanceOverage{}}
}

func shareText[T ~string](s *replayShare, values ...*T) {
	for _, value := range values {
		if *value == "" {
			continue
		}
		held, ok := s.text[string(*value)]
		if !ok {
			held = string(*value)
			s.text[held] = held
		}
		*value = T(held)
	}
}

func shareValue[K comparable, V any](held map[K]*V, key K, value *V) *V {
	if value == nil {
		return nil
	}
	if first, ok := held[key]; ok {
		return first
	}
	held[key] = value
	return value
}

// request shares what one decoded line repeats, before its state is built.
func (s *replayShare) request(r *usagelog.Request) {
	shareText(s, &r.Operation, &r.Conversation, &r.Agent, &r.Account, &r.Route, &r.RouteType, &r.Binding)
	shareText(s, &r.Purpose, &r.RequestedBy, &r.AccountLabel, &r.Vendor, &r.Model, &r.Lane, &r.Class,
		&r.Outcome, &r.Coverage, &r.Reason, &r.CredentialSource, &r.NativeMode, &r.SessionID)
	shareText(s, &r.Mode)
	shareText(s, &r.StopReason)
	shareText(s, &r.Destination)
	shareText(s, &r.CredentialRef)
	if w := r.ModelWindow; w != nil {
		r.ModelWindow = shareValue(s.windows, modelWindowKey{w.ObservationID, w.VendorModelID, w.InputTokenLimit, keyOf(w.ObservedAt)}, w)
	}
	if c := r.ContextCompaction; c != nil {
		r.ContextCompaction = shareValue(s.compactions, *c, c)
	}
	if c := r.Cost; c != nil {
		shareText(s, &c.Amount, &c.Currency, &c.Coverage, &c.ContextBand)
	}
	if o := r.Observation; o != nil {
		shareText(s, &o.Source, &o.SourceKey, &o.Scope, &o.ObservedServiceTier, &o.EvidenceClass, &o.Reason)
		if p := o.ProviderSession; p != nil {
			shareText(s, &p.ProviderSessionID)
		}
		if a := o.Allowance; a != nil {
			shareText(s, &a.RepresentativeClaim)
			a.FiveHour, a.SevenDay = s.allowance(a.FiveHour), s.allowance(a.SevenDay)
			if a.Overage != nil {
				a.Overage = shareValue(s.overages, *a.Overage, a.Overage)
			}
		}
	}
}

func (s *replayShare) allowance(w *seam.AllowanceWindow) *seam.AllowanceWindow {
	if w == nil {
		return nil
	}
	return shareValue(s.allowances, allowanceWindowKey{w.Utilization, w.Status, keyOf(w.ResetsAt)}, w)
}

// state shares the route and model a built state was admitted against.
func (s *replayShare) state(st *attemptState) {
	if m := st.view.Attribution.SelectedRouteModel; m != nil {
		st.view.Attribution.SelectedRouteModel = shareValue(s.models, m.RouteModelIntent, m)
	}
}
