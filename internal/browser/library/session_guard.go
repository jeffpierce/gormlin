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

// The saved session is budgeted against the real writer limit,
// filestore.MaxFileBytes: everything else in window-layout.json is a fixed
// header (version, geometry as int32s, the maximized flag) plus each list's
// key and brackets and the active tab ID. sessionHeaderBound bounds that
// header at its widest (every int32 at its longest, every list present), so a
// session image within sessionBudget always fits the file, whatever the window
// geometry is now or becomes. A geometry-only rewrite of a file this package
// wrote therefore always fits too.
const sessionHeaderBound = 1024

// sessionBudget is the room the session entries have in window-layout.json.
func sessionBudget(activeID string) int {
	return filestore.MaxFileBytes - sessionHeaderBound - jsonStringBound(activeID)
}

// sessionEntryOverhead covers what a tab entry costs in the indented file
// beyond its escaped strings: keys, quotes, ": " separators, indentation,
// pinned, the closed_at stamp and the list punctuation. An entry with empty
// strings measures under 200 bytes; this bounds it.
const sessionEntryOverhead = 256

// answerEntryOverhead bounds an answer reference beyond its escaped strings:
// nine keys, indentation, punctuation and two RFC 3339 timestamps (at most 37
// bytes each with quotes). closeEntryOverhead bounds one close ID line.
const (
	answerEntryOverhead = 512
	closeEntryOverhead  = 16
)

// Lists named in a saved-session omission receipt.
const (
	SessionListOpen          = "open"
	SessionListClosed        = "closed"
	SessionListAnswers       = "answers"
	SessionListClosedAnswers = "closed_answers"
)

// sessionOmission is one entry the saved image leaves out. It stays in Store
// memory (and the running browser); only the file omits it.
type sessionOmission struct {
	list       string
	cause      string                      // omittedBySize, or omittedByCount for the open runaway guard
	tab        seam.BrowserTab             // open and closed lists
	answer     seam.BrowserAnswerReference // answers
	closeID    string                      // closed_answers
	entryBytes int
}

const (
	omittedBySize  = ""
	omittedByCount = "runaway_guard"
)

// key identifies the omission across saves. An open tab is one strip entry
// per ID. Closed entries may share an ID (a retained final tab closes more
// than once), so a closed key is the whole close: ID, time, cause and URL;
// multiplicity covers entries identical in all of them. Answers and close IDs
// are unique by ID.
func (o sessionOmission) key() string {
	switch o.list {
	case SessionListOpen:
		// The cause is part of the key: a tab that moves from the count guard
		// to the size guard is named again, with its new cause.
		return "o\x00" + o.cause + "\x00" + o.tab.ID
	case SessionListAnswers:
		return "a\x00" + o.answer.ID
	case SessionListClosedAnswers:
		return "f\x00" + o.closeID
	}
	return closedTabKey(o.tab)
}

func closedTabKey(tab seam.BrowserTab) string {
	return "c\x00" + tab.ID + "\x00" + strconv.FormatInt(tab.ClosedAt.UnixNano(), 10) + "\x00" + tab.CloseCause + "\x00" + tab.URL
}

// sessionParts is the browser session as the saved image carries it.
type sessionParts struct {
	open     []seam.BrowserTab
	activeID string
	closed   []seam.BrowserTab
	answers  []seam.BrowserAnswerReference
	closes   []string
}

// guardSessionBytes fits the session into sessionBudget, so the whole file
// stays within the writer limit. Priority: the active tab, then the other
// open tabs in strip order, then the answer close IDs, then the answer
// references, then the closed tabs newest first. Open tabs that fit are always
// kept; closed history gets the room left. An entry that doesn't fit is left
// out, later smaller ones may still fit, and every omission is returned for a
// receipt. Kept lists keep their input order. Within budget (the usual case)
// it returns its input unchanged.
//
// The active tab is left out only when its own entry is larger than the whole
// file can hold; the browser never produces such a tab (Chromium refuses URLs
// over 2 MiB and caps titles), so that receipt marks input from outside it.
func guardSessionBytes(in sessionParts) (sessionParts, []sessionOmission) {
	openSize := make([]int, len(in.open))
	closedSize := make([]int, len(in.closed))
	answerSize := make([]int, len(in.answers))
	closeSize := make([]int, len(in.closes))
	total := 0
	for i, t := range in.open {
		openSize[i] = entryBytes(t)
		total += openSize[i]
	}
	for i, t := range in.closed {
		closedSize[i] = entryBytes(t)
		total += closedSize[i]
	}
	for i, a := range in.answers {
		answerSize[i] = answerEntryBytes(a)
		total += answerSize[i]
	}
	for i, id := range in.closes {
		closeSize[i] = jsonStringBound(id) + closeEntryOverhead
		total += closeSize[i]
	}
	budget := sessionBudget(in.activeID)
	if total <= budget {
		return in, nil
	}
	take := func(size int) bool {
		if size > budget {
			return false
		}
		budget -= size
		return true
	}
	out := sessionParts{activeID: in.activeID}
	var omitted []sessionOmission
	keepOpen := make([]bool, len(in.open))
	active := -1
	for i, t := range in.open {
		if in.activeID != "" && t.ID == in.activeID {
			active = i
			keepOpen[i] = take(openSize[i])
			break
		}
	}
	for i := range in.open {
		if i != active {
			keepOpen[i] = take(openSize[i])
		}
	}
	for i, t := range in.open {
		if keepOpen[i] {
			out.open = append(out.open, t)
			continue
		}
		if i == active {
			out.activeID = ""
		}
		omitted = append(omitted, sessionOmission{list: SessionListOpen, tab: t, entryBytes: openSize[i]})
	}
	for i, id := range in.closes {
		if take(closeSize[i]) {
			out.closes = append(out.closes, id)
		} else {
			omitted = append(omitted, sessionOmission{list: SessionListClosedAnswers, closeID: id, entryBytes: closeSize[i]})
		}
	}
	for i, a := range in.answers {
		if take(answerSize[i]) {
			out.answers = append(out.answers, a)
		} else {
			omitted = append(omitted, sessionOmission{list: SessionListAnswers, answer: a, entryBytes: answerSize[i]})
		}
	}
	for i, t := range in.closed {
		if take(closedSize[i]) {
			out.closed = append(out.closed, t)
		} else {
			omitted = append(omitted, sessionOmission{list: SessionListClosed, tab: t, entryBytes: closedSize[i]})
		}
	}
	return out, omitted
}

// answerEntryBytes is an upper bound on what one answer reference adds to the
// indented window-layout.json.
func answerEntryBytes(a seam.BrowserAnswerReference) int {
	return jsonStringBound(a.ID) + jsonStringBound(a.TabID) + jsonStringBound(a.ConversationID) +
		jsonStringBound(a.RequestID) + jsonStringBound(a.OperationID) + jsonStringBound(a.ObservedURL) +
		jsonStringBound(a.State) + answerEntryOverhead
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
		"file_bound", filestore.MaxFileBytes, "entry_bytes", entryBytes, "tab_id", tab.ID, "url", navredact.URL(tab.URL)}
	effect := "open_tab_not_restored_after_restart"
	if list == SessionListClosed {
		effect = "closed_tab_not_reopenable_after_restart"
		args = append(args, "closed_at", closedAtField(tab.ClosedAt), "close_cause", tab.CloseCause)
	} else {
		args = append(args, "pinned", tab.Pinned)
	}
	log.Warn("browser tab left out of saved session by size guard", append(args, "effect", effect)...)
}

// LogSessionAnswerNotSaved is the receipt for one answer reference or answer
// close ID the size guard left out of window-layout.json. Both stay in force
// in this run. After a restart a left-out reference no longer resolves, and a
// left-out close no longer fences its answer ID.
func LogSessionAnswerNotSaved(log *slog.Logger, o sessionOmission) {
	if log == nil {
		log = slog.Default()
	}
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "where", "session_save", "list", o.list,
		"file_bound", filestore.MaxFileBytes, "entry_bytes", o.entryBytes}
	if o.list == SessionListClosedAnswers {
		args = append(args, "answer_id", o.closeID, "effect", "answer_close_not_enforced_after_restart")
		log.Warn("browser answer close left out of saved session by size guard", args...)
		return
	}
	a := o.answer
	args = append(args, "answer_id", a.ID, "tab_id", a.TabID, "conversation_id", a.ConversationID,
		"operation_id", a.OperationID, "state", a.State, "url", navredact.URL(a.ObservedURL),
		"effect", "answer_reference_not_restored_after_restart")
	log.Warn("browser answer reference left out of saved session by size guard", args...)
}

func closedAtField(at time.Time) string {
	if at.IsZero() {
		return CloseCauseNotRecorded
	}
	return at.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
