package library

import (
	"sort"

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

func sessionToLayout(tabs []seam.BrowserTab, activeID string, closed []seam.BrowserTab,
	answers []seam.BrowserAnswerReference, closes map[string]struct{}) layoutfile.Layout {
	// closed is already within the runaway guard (QueueSession and load apply
	// it with receipts); nothing is cut here. Open tabs stay whole in Store
	// memory, so the open guard is applied to this saved image; QueueSession
	// names each tab it leaves out before any caller writes that image.
	open, _ := GuardOpenTabs(tabs, activeID)
	l := layoutfile.Layout{ActiveTabID: activeID, Tabs: tabsToLayout(open), ClosedTabs: closedToLayout(closed)}
	for _, a := range answers {
		l.Answers = append(l.Answers, layoutfile.Answer{ID: a.ID, TabID: a.TabID, ConversationID: a.ConversationID,
			RequestID: a.RequestID, OperationID: a.OperationID, ObservedURL: a.ObservedURL, State: a.State,
			CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt})
	}
	for id := range closes {
		l.ClosedAnswers = append(l.ClosedAnswers, id)
	}
	sort.Strings(l.ClosedAnswers)
	return l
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
