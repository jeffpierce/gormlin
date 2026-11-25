package conversation

import (
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// parseTallyWindow is how long the per-caller counts gather before they are
// written as one line per caller kind. A boot that reads hundreds of
// transcripts writes a handful of lines, not one per read.
const parseTallyWindow = 30 * time.Second

// How a transcript read was served, for the tally.
const (
	readParsed  = "parsed"  // the whole file parsed into memory and kept open
	readScanned = "scanned" // the file streamed through and nothing kept
	readAvoided = "avoided" // no file read: an open parse, a prefilter or a saved answer served it
)

type parseCount struct {
	n, bytes, ms int64
}

type parseKind struct {
	reason string
	how    map[string]*parseCount
	// avoidedBy counts avoided reads by what served them.
	avoidedBy map[string]int64
}

var parseTally = struct {
	mu      sync.Mutex
	started time.Time
	kinds   map[string]*parseKind
	timer   *time.Timer
}{kinds: map[string]*parseKind{}}

// noteTranscriptRead counts one read for its caller kind (the lock site of the
// asker). bytes is the file size and elapsed the read's time; both are zero for
// an avoided read that touched no file. by names what served an avoided read.
func noteTranscriptRead(caller, how, by string, bytes int64, elapsed time.Duration) {
	parseTally.mu.Lock()
	defer parseTally.mu.Unlock()
	kind := parseTally.kinds[caller]
	if kind == nil {
		kind = &parseKind{reason: parseReason(caller), how: map[string]*parseCount{}, avoidedBy: map[string]int64{}}
		parseTally.kinds[caller] = kind
	}
	count := kind.how[how]
	if count == nil {
		count = &parseCount{}
		kind.how[how] = count
	}
	count.n++
	count.bytes += bytes
	count.ms += elapsed.Milliseconds()
	if how == readAvoided && by != "" {
		kind.avoidedBy[by]++
	}
	if parseTally.timer == nil {
		parseTally.started = time.Now()
		parseTally.timer = time.AfterFunc(parseTallyWindow, flushParseTally)
	}
}

// flushParseTally writes the window's counts, one line per caller kind, and
// starts a new window.
func flushParseTally() {
	parseTally.mu.Lock()
	kinds, started := parseTally.kinds, parseTally.started
	parseTally.kinds, parseTally.timer = map[string]*parseKind{}, nil
	parseTally.mu.Unlock()
	callers := make([]string, 0, len(kinds))
	for caller := range kinds {
		callers = append(callers, caller)
	}
	sort.Strings(callers)
	window := time.Since(started).Milliseconds()
	for _, caller := range callers {
		kind := kinds[caller]
		get := func(how string) parseCount {
			if c := kind.how[how]; c != nil {
				return *c
			}
			return parseCount{}
		}
		parsed, scanned, avoided := get(readParsed), get(readScanned), get(readAvoided)
		slog.Default().Info("conversation transcript read summary", "module", string(seam.ModuleConversation),
			"caller", caller, "reason", kind.reason, "window_ms", window,
			"parsed", parsed.n, "parsed_bytes", parsed.bytes, "parsed_ms", parsed.ms,
			"scanned", scanned.n, "scanned_bytes", scanned.bytes, "scanned_ms", scanned.ms,
			"avoided", avoided.n, "avoided_bytes", avoided.bytes, "avoided_by", kind.avoidedBy)
	}
}
