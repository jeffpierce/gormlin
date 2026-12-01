package conversation

import (
	"strings"
	"time"
)

// summaryStats is what this process did with one folder's summaries, for the
// boot receipt: transcripts known, summaries reused and rebuilt (by reason),
// transcripts parsed (by why), and the time spent getting summaries.
type summaryStats struct {
	known   int
	reused  int
	rebuilt map[string]int // summary_missing, summary_changed, summary_unreadable
	parsed  map[string]int // the rebuild reasons, and each start pass that opened a transcript
	took    time.Duration
}

func newSummaryStats() summaryStats {
	return summaryStats{rebuilt: map[string]int{}, parsed: map[string]int{}}
}

// summaryReport is a copy of the stats of one or more folders.
type summaryReport struct {
	known, reused, rebuilt, parsed int
	rebuiltBy, parsedBy            map[string]int
	took                           time.Duration
}

// add adds the book's stats to the report.
func (r *summaryReport) add(b *summaryBook) {
	if r.rebuiltBy == nil {
		r.rebuiltBy, r.parsedBy = map[string]int{}, map[string]int{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r.known += b.stats.known
	r.reused += b.stats.reused
	r.took += b.stats.took
	for reason, n := range b.stats.rebuilt {
		r.rebuilt += n
		r.rebuiltBy[reason] += n
	}
	for reason, n := range b.stats.parsed {
		r.parsed += n
		r.parsedBy[reason] += n
	}
}

// startParses is what this process did with the active and archived
// summaries so far, and every transcript it parsed: those parsed to make a
// summary, those a start pass opened, and as "other" those read for any other
// asker (a conversation the person opened, a rollover predecessor's choice).
func (f *TranscriptFiles) startParses() summaryReport {
	var r summaryReport
	r.add(f.book())
	r.add(summaryBookFor(f.archiveRoot()))
	opened := 0
	for reason, n := range r.parsedBy {
		if !strings.HasPrefix(reason, "summary_") {
			opened += n
		}
	}
	if other := int(f.loads.Load()) - opened; other > 0 {
		r.parsedBy["other"] += other
		r.parsed += other
	}
	return r
}

func (b *summaryBook) rebuiltTotal() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	total := 0
	for _, n := range b.stats.rebuilt {
		total += n
	}
	return total
}

// noteOpened records the pass that may parse a transcript because its summary
// says the pass has work in it. The parse tally is updated only if open really
// parses the transcript; a chunk scan can therefore register and finish with
// no parse counted.
func (f *TranscriptFiles) noteOpened(id, reason string) {
	parsed := f.openState(id) == nil
	if !parsed {
		return
	}
	f.boot.mu.Lock()
	if f.boot.pending == nil {
		f.boot.pending = make(map[string]string)
	}
	f.boot.pending[id] = reason
	f.boot.mu.Unlock()
}
