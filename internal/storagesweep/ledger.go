package storagesweep

import (
	"errors"
	"os"
	"time"
)

// ledgerFile remembers when each archived job went into the archive. A rename keeps the file's own
// times, so the archive folder cannot say how long a job has been archived; the delete thresholds count
// from here. A job the sweep archived is stamped when it moves. A job archived by hand, or before this
// file existed, is stamped the first time a pass sees it, so deletion can only come later than the
// threshold, never earlier. Losing the file restarts every clock and deletes nothing.
const ledgerFile = "storage/sweep_ledger.json"

type ledgerEntry struct {
	Kind string    `json:"kind"`
	At   time.Time `json:"archived_at"`
}

type ledgerDoc struct {
	Version  int                    `json:"version"`
	Archived map[string]ledgerEntry `json:"archived"`
}

type ledger struct {
	entries map[string]ledgerEntry
	dirty   bool
}

func (p *pass) loadLedger() *ledger {
	l := &ledger{entries: map[string]ledgerEntry{}}
	var doc ledgerDoc
	switch err := p.s.cfg.Files.ReadJSON(ledgerFile, &doc); {
	case err == nil:
		if doc.Archived != nil {
			l.entries = doc.Archived
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		p.s.cfg.Log.Warn("storage sweep: the archive ledger could not be read", "module", "storage", "cause", err.Error(),
			"effect", "archive ages start over from now, so nothing archived is deleted early")
		l.dirty = true
	}
	return l
}

func (l *ledger) stamp(id, kind string, at time.Time) {
	l.entries[id] = ledgerEntry{Kind: kind, At: at}
	l.dirty = true
}

func (l *ledger) forget(id string) {
	delete(l.entries, id)
	l.dirty = true
}

func (l *ledger) flush(p *pass) {
	if !l.dirty {
		return
	}
	if err := p.s.cfg.Files.WriteJSON(ledgerFile, ledgerDoc{Version: 1, Archived: l.entries}); err != nil {
		p.s.cfg.Log.Warn("storage sweep: the archive ledger could not be saved", "module", "storage", "cause", err.Error(),
			"effect", "jobs archived in this pass are stamped again at the next pass, so their delete clock starts later")
	}
}
