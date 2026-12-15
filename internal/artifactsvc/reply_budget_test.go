package artifactsvc

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Slot queue plus render can outlast the desktop's window. The caller is
// answered when its reply budget ends, typed as "still being made", the work
// goes on, and its result is cached for the next request; nothing is cached
// as a failure.
func TestPreviewAnswersWhenTheReplyBudgetEndsAndKeepsTheWork(t *testing.T) {
	logs := &childLog{}
	e := newEngine(slog.New(slog.NewTextHandler(logs, nil)))
	e.replyBudget = 150 * time.Millisecond
	e.queueWait = 5 * time.Second
	e.deadline = 5 * time.Second
	for i := 0; i < engineSlots; i++ {
		e.slots <- struct{}{} // every slot busy: the request queues
	}
	ran := make(chan struct{})
	fn := func(context.Context) (result, error) {
		close(ran)
		return result{payload: &payload{}, size: 1}, nil
	}
	ctx, cancel := e.replyContext(context.Background())
	defer cancel()
	began := time.Now()
	_, _, err := e.do(ctx, strings.Repeat("a", 64), "pdf", fn)
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the reply took %s, past its 150ms budget", took)
	}
	var pe *PreviewError
	if !errors.As(err, &pe) || pe.Code != CodeWorking || pe.Message != "This preview is still being made. Try again in a moment, or open or download the file." {
		t.Fatalf("want a typed still-working answer, got %v", err)
	}
	if !strings.Contains(logs.String(), "artifact preview answered before it finished") {
		t.Fatalf("the early answer was not logged: %s", logs.String())
	}
	for i := 0; i < engineSlots; i++ {
		<-e.slots
	}
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the preview stopped when its caller was answered")
	}
	next, cancelNext := e.replyContext(context.Background())
	defer cancelNext()
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, hit, err := e.do(next, strings.Repeat("a", 64), "pdf", func(context.Context) (result, error) {
			t.Fatal("the finished preview was computed again")
			return result{}, nil
		})
		if err == nil && hit && res.payload != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the finished preview was not cached: hit=%v err=%v", hit, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if strings.Contains(logs.String(), "level=WARN") || strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("an early answer was logged as a failure: %s", logs.String())
	}
}

// A caller that goes away is still told "cancelled", not "still working".
func TestPreviewCallerGoneIsNotABudgetAnswer(t *testing.T) {
	e := newEngine(slog.New(slog.NewTextHandler(&childLog{}, nil)))
	for i := 0; i < engineSlots; i++ {
		e.slots <- struct{}{}
	}
	defer func() {
		for i := 0; i < engineSlots; i++ {
			<-e.slots
		}
	}()
	parent, stop := context.WithCancel(context.Background())
	ctx, cancel := e.replyContext(parent)
	defer cancel()
	stop()
	_, _, err := e.do(ctx, strings.Repeat("b", 64), "pdf", func(context.Context) (result, error) { return result{payload: &payload{}}, nil })
	var pe *PreviewError
	if !errors.As(err, &pe) || pe.Code != CodeCancelled {
		t.Fatalf("want cancelled, got %v", err)
	}
}
