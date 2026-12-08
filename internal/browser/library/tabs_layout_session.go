package library

import (
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// savedSession is the browser session window-layout.json carries between runs:
// the tab strip, the recently closed tabs, the retained answer references and
// the answer close fences.
type savedSession struct {
	tabs          []seam.BrowserTab
	activeID      string
	closed        []seam.BrowserTab
	answers       []seam.BrowserAnswerReference
	closedAnswers []string
	// unrecordedClosed counts closed tabs saved before closed_at/close_cause.
	unrecordedClosed int
}

func tabsToLayout(tabs []seam.BrowserTab) []layoutfile.Tab {
	var out []layoutfile.Tab
	for _, t := range tabs {
		out = append(out, layoutfile.Tab{ID: t.ID, URL: t.URL, Title: t.Title, Pinned: t.Pinned, RestoreBasis: t.RestoreBasis})
	}
	return out
}

func tabsFromLayout(in []layoutfile.Tab) []seam.BrowserTab {
	out := make([]seam.BrowserTab, 0, len(in))
	for _, t := range in {
		out = append(out, seam.BrowserTab{ID: t.ID, URL: t.URL, Title: t.Title, Pinned: t.Pinned, RestoreBasis: t.RestoreBasis})
	}
	return out
}

// sessionToLayout builds the saved image. closed is already within the
// closed runaway guard (QueueSession and load apply it with receipts). The
// open runaway guard (GuardOpenTabs) and then the size guard
// (guardSessionBytes) are applied here, to the image only: what they leave out
// stays in Store memory and is returned, for the caller to name.
func sessionToLayout(tabs []seam.BrowserTab, activeID string, closed []seam.BrowserTab,
	answers []seam.BrowserAnswerReference, closes map[string]struct{}) (layoutfile.Layout, []sessionOmission, *sessionMeasure) {
	closeIDs := make([]string, 0, len(closes))
	for id := range closes {
		closeIDs = append(closeIDs, id)
	}
	sort.Strings(closeIDs)
	tabs, countDropped := GuardOpenTabs(tabs, activeID)
	var omitted []sessionOmission
	for _, t := range countDropped {
		omitted = append(omitted, sessionOmission{list: SessionListOpen, cause: omittedByCount, tab: t})
	}
	parts, sized, measured := guardSessionBytes(sessionParts{open: tabs, activeID: activeID, closed: closed, answers: answers, closes: closeIDs})
	omitted = append(omitted, sized...)
	l := layoutfile.Layout{ActiveTabID: parts.activeID, Tabs: tabsToLayout(parts.open), ClosedTabs: closedToLayout(parts.closed)}
	for _, a := range parts.answers {
		l.Answers = append(l.Answers, answerToLayout(a))
	}
	if len(parts.closes) > 0 {
		l.ClosedAnswers = parts.closes
	}
	return l, omitted, measured
}

func answerToLayout(a seam.BrowserAnswerReference) layoutfile.Answer {
	return layoutfile.Answer{ID: a.ID, TabID: a.TabID, ConversationID: a.ConversationID,
		RequestID: a.RequestID, OperationID: a.OperationID, ObservedURL: a.ObservedURL, State: a.State,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
}

// sessionReport is what building a saved image has to log once m.mu is
// released: the omissions not named before, and the exact-size measurement
// when the estimate sent the session there.
type sessionReport struct {
	omitted  []sessionOmission
	measured *sessionMeasure
}

// sessionImageLocked is the saved image of Store memory plus the omissions
// not named before; the caller logs those after releasing m.mu. Caller holds
// m.mu.
func (m *memory) sessionImageLocked() (layoutfile.Layout, sessionReport) {
	l, omitted, measured := sessionToLayout(m.tabs, m.activeID, m.closed, m.answers, m.closes)
	keys := make([]string, len(omitted))
	for i, o := range omitted {
		keys[i] = o.key()
	}
	var fresh []sessionOmission
	for _, i := range m.notSaved.note(keys) {
		fresh = append(fresh, omitted[i])
	}
	return l, sessionReport{omitted: fresh, measured: measured}
}

func logSessionOmissions(r sessionReport) {
	if m := r.measured; m != nil {
		slog.Default().Debug("browser session size guard measured exactly", "module", string(seam.ModuleBrowser),
			"estimate_bytes", m.estimateBytes, "exact_bytes", m.exactBytes, "saved_bytes", m.savedBytes,
			"file_bound", filestore.MaxFileBytes, "left_out", m.leftOut)
	}
	for _, o := range r.omitted {
		switch {
		case o.cause == omittedByCount:
			LogOpenTabNotSaved(slog.Default(), OpenTabNotSavedAtQueue, o.tab)
		case o.cause == omittedUnserializable:
			LogSessionEntryNotSerializable(slog.Default(), o)
		case o.list == SessionListAnswers || o.list == SessionListClosedAnswers:
			LogSessionAnswerNotSaved(slog.Default(), o)
		default:
			LogSessionTabNotSaved(slog.Default(), o.list, o.tab, o.entryBytes)
		}
	}
}

func cloneSessionLayout(l layoutfile.Layout) layoutfile.Layout {
	l.Tabs = append([]layoutfile.Tab(nil), l.Tabs...)
	l.ClosedTabs = append([]layoutfile.ClosedTab(nil), l.ClosedTabs...)
	l.Answers = append([]layoutfile.Answer(nil), l.Answers...)
	l.ClosedAnswers = append([]string(nil), l.ClosedAnswers...)
	return l
}

func sessionFromLayout(l layoutfile.Layout) savedSession {
	s := savedSession{tabs: tabsFromLayout(l.Tabs), activeID: l.ActiveTabID, closedAnswers: l.ClosedAnswers}
	s.closed, s.unrecordedClosed = closedFromLayout(l.ClosedTabs)
	for _, a := range l.Answers {
		s.answers = append(s.answers, seam.BrowserAnswerReference{ID: a.ID, TabID: a.TabID, ConversationID: a.ConversationID,
			RequestID: a.RequestID, OperationID: a.OperationID, ObservedURL: a.ObservedURL, State: a.State,
			CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt})
	}
	return s
}
