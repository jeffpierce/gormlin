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

func TestRenderedPageReturnsCompleteEmptyAfterShortSettle(t *testing.T) {
	s := &renderedSequence{pages: []Page{{DocumentReadyState: "complete"}}}
	page, _, waitMS, failure := readRenderedPage(context.Background(), s, 500*time.Millisecond, time.Millisecond)
	if failure != nil || page.DocumentReadyState != "complete" || page.Text != "" || time.Duration(waitMS)*time.Millisecond < emptyPageSettle || waitMS >= 500 {
		t.Fatalf("page=%+v wait_ms=%d failure=%v", page, waitMS, failure)
	}
}

type lateCompleteRead struct {
	started chan struct{}
	reads   int
	delay   time.Duration
}

func (*lateCompleteRead) Events() <-chan Event { return nil }
func (s *lateCompleteRead) Read(context.Context) (Page, error) {
	s.reads++
	if s.reads == 1 {
		return Page{DocumentReadyState: "interactive"}, nil
	}
	close(s.started)
	time.Sleep(s.delay)
	return Page{DocumentReadyState: "complete"}, context.DeadlineExceeded
}
func (*lateCompleteRead) Close(context.Context) error { return nil }

func TestLastCompleteObservationWinsAfterBound(t *testing.T) {
	s := &lateCompleteRead{started: make(chan struct{}), delay: 600 * time.Millisecond}
	type result struct {
		page    Page
		failure *failure
	}
	done := make(chan result, 1)
	go func() {
		page, _, _, failed := readRenderedPage(context.Background(), s, 500*time.Millisecond, time.Millisecond)
		done <- result{page: page, failure: failed}
	}()
	select {
	case <-s.started:
	case got := <-done:
		t.Fatalf("render wait timed out before the final read began: page=%+v failure=%v", got.page, got.failure)
	}
	got := <-done
	if got.failure != nil || got.page.DocumentReadyState != "complete" {
		t.Fatalf("last complete observation became a timeout: page=%+v failure=%v", got.page, got.failure)
	}
}
