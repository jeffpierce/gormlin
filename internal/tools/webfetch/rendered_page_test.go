package webfetch

import (
	"context"
	"strings"
	"testing"
	"time"
)

type renderedSequence struct {
	pages []Page
	index int
}

type blockedRead struct{ deadline time.Time }

func (*blockedRead) Events() <-chan Event { return nil }
func (s *blockedRead) Read(ctx context.Context) (Page, error) {
	s.deadline, _ = ctx.Deadline()
	<-ctx.Done()
	return Page{}, ctx.Err()
}
func (*blockedRead) Close(context.Context) error { return nil }

func (s *renderedSequence) Events() <-chan Event { return nil }
func (s *renderedSequence) Read(context.Context) (Page, error) {
	page := s.pages[min(s.index, len(s.pages)-1)]
	s.index++
	return page, nil
}
func (*renderedSequence) Close(context.Context) error { return nil }

func TestRenderedPageWaitsForHydratedText(t *testing.T) {
	s := &renderedSequence{pages: []Page{
		{DocumentReadyState: "interactive"},
		{DocumentReadyState: "complete"},
		{DocumentReadyState: "complete", Text: "hydrated page"},
	}}
	page, _, _, failure := readRenderedPage(context.Background(), s, 50*time.Millisecond, time.Millisecond)
	if failure != nil || page.Text != "hydrated page" || s.index < 3 {
		t.Fatalf("page=%+v reads=%d failure=%v", page, s.index, failure)
	}
}

func TestRenderedPageTimeoutNamesIncompleteDocument(t *testing.T) {
	s := &renderedSequence{pages: []Page{{DocumentReadyState: "interactive"}}}
	_, _, _, failure := readRenderedPage(context.Background(), s, 30*time.Millisecond, time.Millisecond)
	if failure == nil || failure.code != "ERR-WEB-FETCH-RENDER-TIMEOUT" || !strings.Contains(failure.message, "document_ready_state=complete") {
		t.Fatalf("render timeout note = %#v", failure)
	}
}

func TestRenderedPageBoundIncludesFirstRead(t *testing.T) {
	started := time.Now()
	s := &blockedRead{}
	_, _, _, failure := readRenderedPage(context.Background(), s, 15*time.Millisecond, time.Millisecond)
	if failure == nil || failure.code != "ERR-WEB-FETCH-RENDER-TIMEOUT" || s.deadline.IsZero() {
		t.Fatalf("blocked first read was not reported with a bounded render timeout: failure=%#v deadline=%v", failure, s.deadline)
	}
	if elapsed := time.Since(started); elapsed < 15*time.Millisecond || elapsed > time.Second {
		t.Fatalf("first read exceeded its render bound: %s", elapsed)
	}
}

func TestRenderedPageReturnsCompleteEmptyAfterBound(t *testing.T) {
	s := &renderedSequence{pages: []Page{{DocumentReadyState: "complete"}}}
	page, _, waitMS, failure := readRenderedPage(context.Background(), s, 30*time.Millisecond, time.Millisecond)
	if failure != nil || page.DocumentReadyState != "complete" || page.Text != "" || waitMS < 30 {
		t.Fatalf("page=%+v wait_ms=%d failure=%v", page, waitMS, failure)
	}
}
