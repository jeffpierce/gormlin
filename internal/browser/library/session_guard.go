package library

import (
	"log/slog"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/navredact"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxSessionTabBytes is the size guard on the tab entries of the saved
// session: open and closed tabs together, measured as they serialize into
// window-layout.json. The whole file is refused past filestore.MaxFileBytes,
// and the open tabs, closed tabs, answers and window geometry all share it, so
// one run of oversized tab data (a long data: URL in many tabs) would
// otherwise fail every session save. Ordinary sessions are a few megabytes;
// past this guard the saved image leaves out the entries that don't fit, each
// named in a WARN receipt. It is a quarter of the file bound so geometry and
// answers always have room.
const MaxSessionTabBytes = filestore.MaxFileBytes / 4

// sessionEntryOverhead covers what an entry costs in the indented file beyond
// its escaped strings: keys, quotes, ": " separators, indentation, pinned, the
// closed_at stamp and the list punctuation. An entry with empty strings
// measures under 200 bytes; this bounds it.
const sessionEntryOverhead = 256

// Lists and causes named in a saved-session omission receipt.
const (
	SessionListOpen   = "open"
	SessionListClosed = "closed"
)

// sessionOmission is one tab the saved image leaves out. The tab stays in
// Store memory (and the running browser); only the file omits it.
type sessionOmission struct {
	list       string
	cause      string // omittedBySize, or omittedByCount for the open runaway guard
	tab        seam.BrowserTab
	entryBytes int
}

const (
	omittedBySize  = ""
	omittedByCount = "runaway_guard"
)

// key identifies the omission across saves. An open tab is one strip entry
// per ID. Closed entries may share an ID (a retained final tab closes more
// than once), so a closed key is the whole close: ID, time, cause and URL;
// multiplicity covers entries identical in all of them.
func (o sessionOmission) key() string {
	if o.list == SessionListOpen {
		// The cause is part of the key: a tab that moves from the count guard
		// to the size guard is named again, with its new cause.
		return "o\x00" + o.cause + "\x00" + o.tab.ID
	}
	return closedTabKey(o.tab)
}

func closedTabKey(tab seam.BrowserTab) string {
	return "c\x00" + tab.ID + "\x00" + strconv.FormatInt(tab.ClosedAt.UnixNano(), 10) + "\x00" + tab.CloseCause + "\x00" + tab.URL
}

// guardSessionBytes fits the open and closed tabs into MaxSessionTabBytes.
// Priority: the active tab, then the other open tabs in strip order, then the
// closed tabs newest first. An entry that doesn't fit is left out and later,
// smaller ones may still fit. kept lists keep their input order. Under the
// guard (the usual case) it returns its inputs unchanged.
func guardSessionBytes(open []seam.BrowserTab, activeID string, closed []seam.BrowserTab) (keptOpen, keptClosed []seam.BrowserTab, omitted []sessionOmission) {
	openSize := make([]int, len(open))
	closedSize := make([]int, len(closed))
	total := 0
	for i, t := range open {
		openSize[i] = entryBytes(t)
		total += openSize[i]
	}
	for i, t := range closed {
		closedSize[i] = entryBytes(t)
		total += closedSize[i]
	}
	if total <= MaxSessionTabBytes {
		return open, closed, nil
	}
	budget := MaxSessionTabBytes
	take := func(size int) bool {
		if size > budget {
			return false
		}
		budget -= size
		return true
	}
	keepOpen := make([]bool, len(open))
	active := -1
	for i, t := range open {
		if activeID != "" && t.ID == activeID {
			active = i
			keepOpen[i] = take(openSize[i])
			break
		}
	}
	for i := range open {
		if i != active {
			keepOpen[i] = take(openSize[i])
		}
	}
	for i, t := range open {
		if keepOpen[i] {
			keptOpen = append(keptOpen, t)
		} else {
			omitted = append(omitted, sessionOmission{list: SessionListOpen, tab: t, entryBytes: openSize[i]})
		}
	}
	for i, t := range closed {
		if take(closedSize[i]) {
			keptClosed = append(keptClosed, t)
		} else {
			omitted = append(omitted, sessionOmission{list: SessionListClosed, tab: t, entryBytes: closedSize[i]})
		}
	}
	return keptOpen, keptClosed, omitted
}

// entryBytes is an upper bound on what one tab entry adds to the indented
// window-layout.json: its strings as encoding/json escapes them, plus
// sessionEntryOverhead for keys, punctuation, indentation and closed_at.
func entryBytes(t seam.BrowserTab) int {
	return jsonStringBound(t.ID) + jsonStringBound(t.URL) + jsonStringBound(t.Title) +
		jsonStringBound(t.RestoreBasis) + jsonStringBound(t.CloseCause) + sessionEntryOverhead
}

// jsonStringBound bounds the encoded length of s, without its quotes, as
// encoding/json writes it (HTML escaping on): '<', '>', '&' and control bytes
// become six-byte \u escapes, '"' and '\\' two bytes. In valid UTF-8 a
// multibyte rune is copied, except U+2028 and U+2029 (three bytes, written as
// six), so each 0xE2 lead byte counts four. In invalid UTF-8 every byte at or
// above 0x80 counts six (\ufffd).
func jsonStringBound(s string) int {
	valid := utf8.ValidString(s)
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c < 0x20 || c == '<' || c == '>' || c == '&':
			n += 6
		case c == '"' || c == '\\':
			n += 2
		case c < utf8.RuneSelf:
			n++
		case !valid:
			n += 6
		case c == 0xE2:
			n += 4
		default:
			n++
		}
	}
	return n
}

// receiptLedger remembers which omissions have been named, as a multiset of
// keys equal to the latest set. note returns the omissions that are new since
// the previous call (an entry named once is not re-paged while it stays out;
// one that came back and is left out again is named again) and replaces the
// ledger with the current set, so it never outgrows the current omissions.
type receiptLedger map[string]int

func (l *receiptLedger) note(keys []string) (fresh []int) {
	next := make(receiptLedger, len(keys))
	for i, k := range keys {
		next[k]++
		if next[k] > (*l)[k] {
			fresh = append(fresh, i)
		}
	}
	if len(next) == 0 {
		next = nil
	}
	*l = next
	return fresh
}

// LogSessionTabNotSaved is the receipt for one tab the size guard left out of
// window-layout.json. The tab is still open (or reopenable) in this run; it
// will not come back after a restart.
func LogSessionTabNotSaved(log *slog.Logger, list string, tab seam.BrowserTab, entryBytes int) {
	if log == nil {
		log = slog.Default()
	}
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "where", "session_save", "list", list,
		"guard_bytes", MaxSessionTabBytes, "entry_bytes", entryBytes, "tab_id", tab.ID, "url", navredact.URL(tab.URL)}
	effect := "open_tab_not_restored_after_restart"
	if list == SessionListClosed {
		effect = "closed_tab_not_reopenable_after_restart"
		args = append(args, "closed_at", closedAtField(tab.ClosedAt), "close_cause", tab.CloseCause)
	} else {
		args = append(args, "pinned", tab.Pinned)
	}
	log.Warn("browser tab left out of saved session by size guard", append(args, "effect", effect)...)
}

func closedAtField(at time.Time) string {
	if at.IsZero() {
		return CloseCauseNotRecorded
	}
	return at.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
