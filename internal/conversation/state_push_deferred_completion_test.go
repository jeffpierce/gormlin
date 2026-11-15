package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type completionFixtureSink struct{ changed func() }

func (s completionFixtureSink) Changed(seam.StateTopic, string, int64) { s.changed() }

func TestDeferredCompletionWaitsForCallbacksAndJoinedScopes(t *testing.T) {
	previous := stateSink.Load()
	defer stateSink.Store(previous)
	var order []string
	(&Store{}).SetStateChangeSink(completionFixtureSink{changed: func() { order = append(order, "event") }})
	outer, finishOuter := stateNotificationScope(context.Background())
	inner, finishInner := stateNotificationScope(outer)
	finishAfterStateNotifications(inner, func() { order = append(order, "done") })
	notifyStateContext(inner, seam.StateTopicJobs, seam.StateScopeGlobal, 0)
	finishOuter()
	if len(order) != 0 {
		t.Fatalf("outer scope released a joined owner: %v", order)
	}
	finishInner()
	if len(order) != 2 || order[0] != "event" || order[1] != "done" {
		t.Fatalf("notification and owner completion order: %v", order)
	}
	finishInner()
	if len(order) != 2 {
		t.Fatalf("completion repeated: %v", order)
	}
}

func TestDeferredCompletionReleasesAfterNotificationPanic(t *testing.T) {
	previous := stateSink.Load()
	defer stateSink.Store(previous)
	(&Store{}).SetStateChangeSink(completionFixtureSink{changed: func() { panic("synthetic notification panic") }})
	ctx, finish := stateNotificationScope(context.Background())
	released := false
	finishAfterStateNotifications(ctx, func() { released = true })
	notifyStateContext(ctx, seam.StateTopicJobs, seam.StateScopeGlobal, 0)
	func() {
		defer func() { _ = recover() }()
		finish()
	}()
	if !released {
		t.Fatal("notification panic leaked an owner registration")
	}
}

func TestDeferredCompletionContinuesAfterFinalizerPanic(t *testing.T) {
	ctx, finish := stateNotificationScope(context.Background())
	released := false
	finishAfterStateNotifications(ctx, func() { panic("synthetic finalizer panic") })
	finishAfterStateNotifications(ctx, func() { released = true })
	func() {
		defer func() { _ = recover() }()
		finish()
	}()
	if !released {
		t.Fatal("one finalizer panic leaked another owner registration")
	}
}
