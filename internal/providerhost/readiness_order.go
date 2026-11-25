package providerhost

import "sync"

// A route's readiness comes from two stores that share no sequence: model
// listings (modeldiscovery) and provider replies (usage). Their finish times
// are wall-clock readings, so a clock step can make an older success look
// newer than a later failure. Instead, each projection numbers a signal the
// first time it sees it; the highest number is the newest. Signals first seen
// in the same read share a number, and the failure wins that tie.
//
// The ledger lives per Resources, not per AdminReader: callers build a fresh
// reader for each topology read (cmd/gormlin/window_startup.go,
// enrollment_route_v2.go, account_admin.go). It holds one entry per route and
// source, so it stays as small as the route list.

type readinessSource int

const (
	readinessFromListing readinessSource = iota
	readinessFromReply
	readinessSourceCount
)

type readinessSeen struct {
	key string
	seq uint64
}

type readinessLedger struct {
	mu     sync.Mutex
	next   uint64
	routes map[string]*[readinessSourceCount]readinessSeen
}

var readinessLedgers sync.Map // *Resources -> *readinessLedger

func readinessLedgerFor(resources *Resources) *readinessLedger {
	if ledger, ok := readinessLedgers.Load(resources); ok {
		return ledger.(*readinessLedger)
	}
	ledger, _ := readinessLedgers.LoadOrStore(resources, &readinessLedger{routes: map[string]*[readinessSourceCount]readinessSeen{}})
	return ledger.(*readinessLedger)
}

// number gives each signal of one route its first-seen sequence. A signal
// whose key differs from the one last seen for its source is new and gets
// this read's number.
func (l *readinessLedger) number(routeID string, signals []readinessSignal) {
	if len(signals) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := l.routes[routeID]
	if seen == nil {
		seen = &[readinessSourceCount]readinessSeen{}
		l.routes[routeID] = seen
	}
	l.next++
	for i := range signals {
		entry := &seen[signals[i].source]
		if entry.key != signals[i].key {
			entry.key, entry.seq = signals[i].key, l.next
		}
		signals[i].seq = entry.seq
	}
}

// latestReadinessSignal picks the newest signal by first-seen sequence; on a
// tie the failure wins. It also names the basis for the debug log.
func latestReadinessSignal(signals []readinessSignal) (*readinessSignal, string) {
	switch len(signals) {
	case 0:
		return nil, "no_signal"
	case 1:
		return &signals[0], "single_signal"
	}
	latest, basis := signals[0], "first_seen_sequence"
	for _, signal := range signals[1:] {
		switch {
		case signal.seq > latest.seq:
			latest, basis = signal, "first_seen_sequence"
		case signal.seq == latest.seq:
			basis = "seen_in_same_read"
			if signal.ok != latest.ok {
				basis = "seen_in_same_read_failure_wins"
			}
			if !signal.ok {
				latest = signal
			}
		}
	}
	return &latest, basis
}

func readinessSeqValue(signals []readinessSignal, source readinessSource) any {
	for _, signal := range signals {
		if signal.source == source {
			return signal.seq
		}
	}
	return "not_observed"
}
