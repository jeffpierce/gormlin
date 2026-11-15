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
}

func tabsToLayout(tabs []seam.BrowserTab, limit int) []layoutfile.Tab {
	var out []layoutfile.Tab
	for _, t := range tabs {
		if limit > 0 && len(out) == limit {
			break
		}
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
	l := layoutfile.Layout{ActiveTabID: activeID, Tabs: tabsToLayout(tabs, 0), ClosedTabs: tabsToLayout(closed, layoutfile.MaxTabs)}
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
	l.ClosedTabs = append([]layoutfile.Tab(nil), l.ClosedTabs...)
	l.Answers = append([]layoutfile.Answer(nil), l.Answers...)
	l.ClosedAnswers = append([]string(nil), l.ClosedAnswers...)
	return l
}

func sessionFromLayout(l layoutfile.Layout) savedSession {
	s := savedSession{tabs: tabsFromLayout(l.Tabs), activeID: l.ActiveTabID, closed: tabsFromLayout(l.ClosedTabs),
		closedAnswers: l.ClosedAnswers}
	for _, a := range l.Answers {
		s.answers = append(s.answers, seam.BrowserAnswerReference{ID: a.ID, TabID: a.TabID, ConversationID: a.ConversationID,
			RequestID: a.RequestID, OperationID: a.OperationID, ObservedURL: a.ObservedURL, State: a.State,
			CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt})
	}
	return s
}
