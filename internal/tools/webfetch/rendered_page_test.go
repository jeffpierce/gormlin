package webfetch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

type renderedSequence struct {
	pages []Page
	index int
}

type blockedRead struct{ deadline time.Time }

func (*blockedRead) Events() <-chan Event { return nil }
func (*blockedRead) Commits() int         { return 0 }
func (*blockedRead) SiteRefusal() Event   { return Event{} }
func (s *blockedRead) Read(ctx context.Context) (Page, error) {
	s.deadline, _ = ctx.Deadline()
	<-ctx.Done()
	return Page{}, ctx.Err()
}
func (*blockedRead) Close(context.Context) error { return nil }
func (*blockedRead) Extract(context.Context, string) (dom.Extraction, error) {
	return dom.Extraction{}, errors.New("not extracted")
}

func (s *renderedSequence) Events() <-chan Event { return nil }
func (*renderedSequence) Commits() int           { return 0 }
func (*renderedSequence) SiteRefusal() Event     { return Event{} }
func (s *renderedSequence) Read(context.Context) (Page, error) {
	page := s.pages[min(s.index, len(s.pages)-1)]
	s.index++
	return page, nil
}
func (*renderedSequence) Close(context.Context) error { return nil }
func (*renderedSequence) Extract(context.Context, string) (dom.Extraction, error) {
	return dom.Extraction{}, errors.New("not extracted")
}

func TestRenderedPageWaitsForHydratedText(t *testing.T) {
	s := &renderedSequence{pages: []Page{
		{DocumentReadyState: "interactive"},
		{DocumentReadyState: "complete"},
		{DocumentReadyState: "complete", Text: "hydrated page"},
	}}
	page, _, _, failure := readRenderedPage(context.Background(), s, 50*time.Millisecond, time.Millisecond, false)
	if failure != nil || page.Text != "hydrated page" || s.index < 3 {
		t.Fatalf("page=%+v reads=%d failure=%v", page, s.index, failure)
	}
}

func TestRenderedPageTimeoutNamesIncompleteDocument(t *testing.T) {
	s := &renderedSequence{pages: []Page{{DocumentReadyState: "interactive"}}}
	_, _, _, failure := readRenderedPage(context.Background(), s, 30*time.Millisecond, time.Millisecond, false)
	if failure == nil || failure.code != "ERR-WEB-FETCH-RENDER-TIMEOUT" || !strings.Contains(failure.message, "document_ready_state=complete") {
		t.Fatalf("render timeout note = %#v", failure)
	}
}

func TestRenderedPageBoundIncludesFirstRead(t *testing.T) {
	started := time.Now()
	s := &blockedRead{}
	_, _, _, failure := readRenderedPage(context.Background(), s, 15*time.Millisecond, time.Millisecond, false)
	if failure == nil || failure.code != "ERR-WEB-FETCH-RENDER-TIMEOUT" || s.deadline.IsZero() {
		t.Fatalf("blocked first read was not reported with a bounded render timeout: failure=%#v deadline=%v", failure, s.deadline)
	}
	if elapsed := time.Since(started); elapsed < 15*time.Millisecond || elapsed > time.Second {
		t.Fatalf("first read exceeded its render bound: %s", elapsed)
	}
}

// completeThenStalled answers one complete, empty page, then every later read
// blocks until its context ends and returns Page{} with the error, as the
// production session does (cmd/gormlin/webfetch_host.go).
type completeThenStalled struct{ reads int }

func (*completeThenStalled) Events() <-chan Event { return nil }
func (*completeThenStalled) Commits() int         { return 0 }
func (*completeThenStalled) SiteRefusal() Event   { return Event{} }
func (s *completeThenStalled) Read(ctx context.Context) (Page, error) {
	s.reads++
	if s.reads == 1 {
		return Page{DocumentReadyState: "complete"}, nil
	}
	<-ctx.Done()
	return Page{}, ctx.Err()
}
func (*completeThenStalled) Close(context.Context) error { return nil }
func (*completeThenStalled) Extract(context.Context, string) (dom.Extraction, error) {
	return dom.Extraction{}, errors.New("not extracted")
}

// Review of dagdiag3 (child result 81ab3928), finding 1: a page that was
// complete and empty came back as ERR-WEB-FETCH-RENDER-TIMEOUT whenever the
// read in flight at the bound overran it, because the production session
// answers Page{} plus an error on its deadline.
func TestRenderedPageCompleteEmptyIsNotATimeoutWhenTheLastReadOverruns(t *testing.T) {
	s := &completeThenStalled{}
	page, _, _, failure := readRenderedPage(context.Background(), s, 40*time.Millisecond, time.Millisecond, false)
	if failure != nil || page.DocumentReadyState != "complete" || page.Text != "" || s.reads < 2 {
		t.Fatalf("page=%+v reads=%d failure=%v", page, s.reads, failure)
	}
}

func TestRenderedPageReturnsCompleteEmptyAfterBound(t *testing.T) {
	s := &renderedSequence{pages: []Page{{DocumentReadyState: "complete"}}}
	page, _, waitMS, failure := readRenderedPage(context.Background(), s, 30*time.Millisecond, time.Millisecond, false)
	if failure != nil || page.DocumentReadyState != "complete" || page.Text != "" || waitMS < 30 {
		t.Fatalf("page=%+v wait_ms=%d failure=%v", page, waitMS, failure)
	}
}
